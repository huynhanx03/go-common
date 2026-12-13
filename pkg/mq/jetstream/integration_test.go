//go:build integration

package jetstream

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/huynhanx03/go-common/pkg/mq/consumer"
	"github.com/huynhanx03/go-common/pkg/testutil/containers"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

func TestConsumerSettlesSuccessAndRetriesFailedHandler(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	server := containers.NATSForTest(t)

	connection, err := nats.Connect(server.URL())
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	js, err := jetstream.New(connection)
	if err != nil {
		t.Fatal(err)
	}
	_, err = js.CreateStream(ctx, jetstream.StreamConfig{Name: "TEST", Subjects: []string{"test.*"}, Storage: jetstream.MemoryStorage})
	if err != nil {
		t.Fatal(err)
	}
	_, err = js.CreateOrUpdateConsumer(ctx, "TEST", jetstream.ConsumerConfig{
		Durable: "worker", AckPolicy: jetstream.AckExplicitPolicy, AckWait: 10 * time.Second, MaxAckPending: 4,
	})
	if err != nil {
		t.Fatal(err)
	}

	client, err := NewClient(Config{URLs: []string{server.URL()}, Name: "test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		shutdownContext, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer shutdownCancel()
		if err := client.Shutdown(shutdownContext); err != nil {
			t.Errorf("shut down JetStream client: %v", err)
		}
	})

	var handled atomic.Int32
	firstAttempt := make(chan struct{}, 1)
	secondAttempt := make(chan struct{}, 1)
	consumerClient, err := client.Consume(ctx, ConsumerConfig{
		Stream: "TEST", Durable: "worker", Workers: 1, QueueCapacity: 2, BatchSize: 1,
		FetchWait: 100 * time.Millisecond, RetryDelay: 20 * time.Millisecond, ProgressInterval: time.Second,
	}, func(_ context.Context, message consumer.Message) (consumer.Outcome, error) {
		if handled.Add(1) == 1 {
			firstAttempt <- struct{}{}
			return consumer.Retry, nil
		}
		select {
		case secondAttempt <- struct{}{}:
		default:
		}
		return consumer.Success, nil
	}, nil)
	if err != nil {
		t.Fatal(err)
	}

	_, err = client.Publish(ctx, "test.ready", consumer.Message{ID: "stable-1", Topic: "test.ready", Value: []byte("payload")})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-firstAttempt:
	case <-ctx.Done():
		t.Fatalf("timed out waiting for first delivery; handler calls=%d: %v", handled.Load(), ctx.Err())
	}
	select {
	case <-secondAttempt:
	case <-ctx.Done():
		t.Fatalf("timed out waiting for redelivery; handler calls=%d: %v", handled.Load(), ctx.Err())
	}
	if err := consumerClient.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	stats, err := client.ConsumerStats(ctx, "TEST", "worker")
	if err != nil {
		t.Fatalf("ConsumerStats() after drain: %v", err)
	}
	if got := handled.Load(); got != 2 {
		t.Fatalf("handler calls = %d, want one retry followed by one successful delivery", got)
	}
	if stats.Pending != 0 || stats.AckPending != 0 {
		t.Fatalf("final consumer stats = %+v; want no pending or unsettled messages", stats)
	}
}

func TestPublisherDeduplicatesOutboxReplayWithinStreamWindow(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	server := containers.NATSForTest(t)

	connection, err := nats.Connect(server.URL())
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	api, err := jetstream.New(connection)
	if err != nil {
		t.Fatal(err)
	}
	stream, err := api.CreateStream(ctx, jetstream.StreamConfig{
		Name: "EVENTS", Subjects: []string{"events.*"}, Storage: jetstream.MemoryStorage,
		Duplicates: time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewClient(Config{URLs: []string{server.URL()}, Name: "publisher-test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		shutdownContext, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer shutdownCancel()
		if err := client.Shutdown(shutdownContext); err != nil {
			t.Errorf("shut down JetStream client: %v", err)
		}
	})

	message := consumer.Message{ID: "outbox-42", Topic: "events.created", Value: []byte("payload")}
	first, err := client.Publish(ctx, message.Topic, message)
	if err != nil {
		t.Fatal(err)
	}
	second, err := client.Publish(ctx, message.Topic, message)
	if err != nil {
		t.Fatal(err)
	}
	if first.Reference != second.Reference {
		t.Fatalf("replay references differ: %q and %q", first.Reference, second.Reference)
	}
	info, err := stream.Info(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if info.State.Msgs != 1 {
		t.Fatalf("stored messages = %d, want one deduplicated record", info.State.Msgs)
	}
}
