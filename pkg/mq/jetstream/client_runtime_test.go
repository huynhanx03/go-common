package jetstream

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/huynhanx03/go-common/pkg/mq/consumer"
	"github.com/nats-io/nats.go"
	jsapi "github.com/nats-io/nats.go/jetstream"
)

func TestClientHealthAndStatsReadNATSState(t *testing.T) {
	consumer := &statsConsumer{info: &jsapi.ConsumerInfo{NumPending: 12, NumAckPending: 3, NumRedelivered: 2}}
	stream := &statsStream{info: &jsapi.StreamInfo{State: jsapi.StreamState{Msgs: 20, Bytes: 4096, Consumers: 2}}}
	connection := &runtimeConnection{}
	client := &Client{
		connection: connection,
		api:        &statsJetStream{consumer: consumer, stream: stream},
		done:       make(chan struct{}),
	}
	ctx := context.Background()
	if err := client.Check(ctx); err != nil {
		t.Fatalf("Check() error = %v", err)
	}
	if connection.flushCalls.Load() != 1 {
		t.Fatalf("flush calls = %d, want 1", connection.flushCalls.Load())
	}

	consumerStats, err := client.ConsumerStats(ctx, "JOBS", "judge-worker")
	if err != nil {
		t.Fatalf("ConsumerStats() error = %v", err)
	}
	if consumerStats.Pending != 12 || consumerStats.AckPending != 3 || consumerStats.Redelivered != 2 {
		t.Fatalf("ConsumerStats() = %#v", consumerStats)
	}
	streamStats, err := client.StreamStats(ctx, "JOBS")
	if err != nil {
		t.Fatalf("StreamStats() error = %v", err)
	}
	if streamStats.Messages != 20 || streamStats.Bytes != 4096 || streamStats.Consumers != 2 {
		t.Fatalf("StreamStats() = %#v", streamStats)
	}

	api := client.api.(*statsJetStream)
	api.consumerErr = errors.New("durable missing")
	if _, err := client.ConsumerStats(ctx, "JOBS", "missing"); !errors.Is(err, api.consumerErr) {
		t.Fatalf("ConsumerStats() error = %v, want %v", err, api.consumerErr)
	}
	api.consumerErr = nil
	consumer.err = errors.New("consumer info failed")
	if _, err := client.ConsumerStats(ctx, "JOBS", "judge-worker"); !errors.Is(err, consumer.err) {
		t.Fatalf("ConsumerStats() info error = %v, want %v", err, consumer.err)
	}
	api.streamErr = errors.New("stream missing")
	if _, err := client.StreamStats(ctx, "JOBS"); !errors.Is(err, api.streamErr) {
		t.Fatalf("StreamStats() error = %v, want %v", err, api.streamErr)
	}
	api.streamErr = nil
	stream.err = errors.New("stream info failed")
	if _, err := client.StreamStats(ctx, "JOBS"); !errors.Is(err, stream.err) {
		t.Fatalf("StreamStats() info error = %v, want %v", err, stream.err)
	}
}

func TestClientHealthAndStatsSurfaceAvailabilityAndServerErrors(t *testing.T) {
	serverErr := errors.New("NATS unavailable")
	connection := &runtimeConnection{flushErr: serverErr}
	client := &Client{connection: connection, api: &statsJetStream{}, done: make(chan struct{})}
	if err := client.Check(context.Background()); !errors.Is(err, serverErr) {
		t.Fatalf("Check() error = %v, want %v", err, serverErr)
	}
	if err := client.Check(nil); !errors.Is(err, ErrClientUnavailable) {
		t.Fatalf("Check(nil) error = %v", err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := client.Check(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("Check(canceled) error = %v", err)
	}
	client.closed.Store(true)
	if err := client.Check(context.Background()); !errors.Is(err, ErrClientUnavailable) {
		t.Fatalf("Check(closed) error = %v", err)
	}
	if _, err := client.ConsumerStats(context.Background(), "bad name", "worker"); !errors.Is(err, ErrClientUnavailable) {
		t.Fatalf("ConsumerStats(invalid name) error = %v", err)
	}
	if _, err := client.StreamStats(context.Background(), "bad name"); !errors.Is(err, ErrClientUnavailable) {
		t.Fatalf("StreamStats(invalid name) error = %v", err)
	}
}

func TestClientShutdownDrainsOnceAndReturnsDrainFailure(t *testing.T) {
	want := errors.New("drain failed")
	connection := &runtimeConnection{drainErr: want}
	client := &Client{connection: connection, done: make(chan struct{})}
	for range 2 {
		if err := client.Shutdown(context.Background()); !errors.Is(err, want) {
			t.Fatalf("Shutdown() error = %v, want %v", err, want)
		}
	}
	if connection.drainCalls.Load() != 1 {
		t.Fatalf("Drain() calls = %d, want once", connection.drainCalls.Load())
	}
	if _, err := client.StreamStats(context.Background(), "JOBS"); !errors.Is(err, ErrClientUnavailable) {
		t.Fatalf("stats after shutdown error = %v", err)
	}
}

func TestClientShutdownClosesConnectionWhenGracePeriodExpires(t *testing.T) {
	connection := &runtimeConnection{drainStarted: make(chan struct{}), drainRelease: make(chan struct{})}
	client := &Client{connection: connection, done: make(chan struct{})}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancel()
	if err := client.Shutdown(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Shutdown() error = %v, want deadline exceeded", err)
	}
	if connection.closeCalls.Load() != 1 || connection.drainCalls.Load() != 1 {
		t.Fatalf("Drain() calls=%d Close() calls=%d", connection.drainCalls.Load(), connection.closeCalls.Load())
	}
}

func TestClientPublishWaitsForJetStreamConfirmationAndRejectsClosedClient(t *testing.T) {
	stub := &publisherStub{ack: &jsapi.PubAck{Stream: "EVENTS", Sequence: 7}}
	client := &Client{api: &statsJetStream{publisher: stub}}
	message := consumer.Message{ID: "event-7", Topic: "events.created", Value: []byte("payload")}
	ack, err := client.Publish(context.Background(), message.Topic, message)
	if err != nil {
		t.Fatalf("Publish() error = %v", err)
	}
	if ack.Reference != "EVENTS:7" || stub.calls.Load() != 1 {
		t.Fatalf("publish ack=%#v NATS calls=%d", ack, stub.calls.Load())
	}
	client.closed.Store(true)
	if _, err := client.Publish(context.Background(), message.Topic, message); !errors.Is(err, ErrClientClosed) {
		t.Fatalf("Publish() after shutdown error = %v", err)
	}
	if stub.calls.Load() != 1 {
		t.Fatalf("closed client sent an additional publish: calls=%d", stub.calls.Load())
	}
}

type runtimeConnection struct {
	flushErr     error
	drainErr     error
	drainStarted chan struct{}
	drainRelease chan struct{}
	flushCalls   atomic.Int32
	drainCalls   atomic.Int32
	closeCalls   atomic.Int32
	startedOnce  sync.Once
	closeOnce    sync.Once
}

func (connection *runtimeConnection) FlushWithContext(context.Context) error {
	connection.flushCalls.Add(1)
	return connection.flushErr
}

func (connection *runtimeConnection) Drain() error {
	connection.drainCalls.Add(1)
	if connection.drainStarted != nil {
		connection.startedOnce.Do(func() { close(connection.drainStarted) })
	}
	if connection.drainRelease != nil {
		<-connection.drainRelease
	}
	return connection.drainErr
}

func (connection *runtimeConnection) Close() {
	connection.closeCalls.Add(1)
	if connection.drainRelease != nil {
		connection.closeOnce.Do(func() { close(connection.drainRelease) })
	}
}

type statsJetStream struct {
	jsapi.JetStream
	consumer    jsapi.Consumer
	stream      jsapi.Stream
	consumerErr error
	streamErr   error
	publisher   *publisherStub
}

func (api *statsJetStream) Consumer(context.Context, string, string) (jsapi.Consumer, error) {
	return api.consumer, api.consumerErr
}

func (api *statsJetStream) Stream(context.Context, string) (jsapi.Stream, error) {
	return api.stream, api.streamErr
}

func (api *statsJetStream) PublishMsg(ctx context.Context, message *nats.Msg, options ...jsapi.PublishOpt) (*jsapi.PubAck, error) {
	return api.publisher.PublishMsg(ctx, message, options...)
}

type statsConsumer struct {
	jsapi.Consumer
	info *jsapi.ConsumerInfo
	err  error
}

func (consumer *statsConsumer) Info(context.Context) (*jsapi.ConsumerInfo, error) {
	return consumer.info, consumer.err
}

type statsStream struct {
	jsapi.Stream
	info *jsapi.StreamInfo
	err  error
}

func (stream *statsStream) Info(context.Context, ...jsapi.StreamInfoOpt) (*jsapi.StreamInfo, error) {
	return stream.info, stream.err
}
