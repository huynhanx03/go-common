//go:build integration

package containers

import (
	"context"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

func TestNATSServerRunsDurableJetStream(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	server := NATSForTest(t)

	connection, err := nats.Connect(server.URL())
	if err != nil {
		t.Fatalf("connect to NATS: %v", err)
	}
	t.Cleanup(connection.Close)

	js, err := jetstream.New(connection)
	if err != nil {
		t.Fatalf("create JetStream API: %v", err)
	}
	stream, err := js.CreateStream(ctx, jetstream.StreamConfig{
		Name:      "CONTAINER_TEST",
		Subjects:  []string{"container-test.>"},
		Storage:   jetstream.FileStorage,
		Retention: jetstream.WorkQueuePolicy,
	})
	if err != nil {
		t.Fatalf("create JetStream stream: %v", err)
	}
	consumer, err := stream.CreateConsumer(ctx, jetstream.ConsumerConfig{
		Durable:   "container-test",
		AckPolicy: jetstream.AckExplicitPolicy,
	})
	if err != nil {
		t.Fatalf("create durable consumer: %v", err)
	}
	if _, err := js.Publish(ctx, "container-test.message", []byte("ready")); err != nil {
		t.Fatalf("publish JetStream message: %v", err)
	}

	batch, err := consumer.Fetch(1, jetstream.FetchMaxWait(time.Second))
	if err != nil {
		t.Fatalf("fetch JetStream message: %v", err)
	}
	for message := range batch.Messages() {
		if got := string(message.Data()); got != "ready" {
			t.Fatalf("message data = %q, want ready", got)
		}
		if err := message.DoubleAck(ctx); err != nil {
			t.Fatalf("ack JetStream message: %v", err)
		}
	}
	if err := batch.Error(); err != nil {
		t.Fatalf("read JetStream batch: %v", err)
	}
}
