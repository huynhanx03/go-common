package jetstream

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/huynhanx03/go-common/pkg/mq/consumer"
	"github.com/nats-io/nats.go"
	jsapi "github.com/nats-io/nats.go/jetstream"
)

func TestConsumeUsesContinuousPullAndAcknowledgesCompletedWork(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	message := &runtimeMessage{
		header: nats.Header{jsapi.MsgIDHeader: []string{"job-1"}},
		metadata: &jsapi.MsgMetadata{
			Stream: "JOBS", Sequence: jsapi.SequencePair{Stream: 1},
			Timestamp: time.Now(), NumDelivered: 1,
		},
		data: []byte("payload"),
	}
	iterator := &runtimeIterator{messages: []jsapi.Msg{message}}
	pull := &runtimePullConsumer{iterator: iterator}
	client := &Client{api: &runtimeJetStream{consumer: pull}}
	handled := make(chan struct{})

	worker, err := client.Consume(ctx, ConsumerConfig{
		Stream: "JOBS", Durable: "worker", Workers: 1, QueueCapacity: 1, BatchSize: 1,
		FetchWait: time.Second, RetryDelay: time.Millisecond, ProgressInterval: time.Second,
	}, func(context.Context, consumer.Message) (consumer.Outcome, error) {
		close(handled)
		return consumer.Success, nil
	}, nil)
	if err != nil {
		t.Fatalf("Consume() error = %v", err)
	}
	select {
	case <-handled:
	case <-time.After(time.Second):
		t.Fatal("consumer did not handle the message")
	}
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), time.Second)
	defer shutdownCancel()
	if err := worker.Shutdown(shutdownCtx); err != nil {
		t.Fatalf("Shutdown() error = %v", err)
	}

	if got := pull.messagesCalls.Load(); got != 1 {
		t.Errorf("continuous pull subscriptions = %d, want 1", got)
	}
	if got := message.ackCalls.Load(); got != 1 {
		t.Errorf("asynchronous acknowledgements = %d, want 1", got)
	}
	if got := message.doubleAckCalls.Load(); got != 0 {
		t.Errorf("synchronous acknowledgements = %d, want 0", got)
	}
	if !iterator.stopped.Load() {
		t.Error("pull iterator was not stopped")
	}
}

type runtimeJetStream struct {
	jsapi.JetStream
	consumer jsapi.Consumer
	err      error
}

func (stream *runtimeJetStream) Consumer(context.Context, string, string) (jsapi.Consumer, error) {
	return stream.consumer, stream.err
}

type runtimePullConsumer struct {
	jsapi.Consumer
	iterator      jsapi.MessagesContext
	messagesCalls atomic.Int32
}

func (pull *runtimePullConsumer) Messages(...jsapi.PullMessagesOpt) (jsapi.MessagesContext, error) {
	pull.messagesCalls.Add(1)
	return pull.iterator, nil
}

type runtimeIterator struct {
	messages []jsapi.Msg
	index    atomic.Int32
	stopped  atomic.Bool
	nextErr  error
	onStop   func()
}

func (iterator *runtimeIterator) Next(...jsapi.NextOpt) (jsapi.Msg, error) {
	index := int(iterator.index.Add(1) - 1)
	if index < len(iterator.messages) {
		return iterator.messages[index], nil
	}
	if iterator.nextErr != nil {
		return nil, iterator.nextErr
	}
	return nil, nats.ErrTimeout
}

func (iterator *runtimeIterator) Stop() {
	iterator.stopped.Store(true)
	if iterator.onStop != nil {
		iterator.onStop()
	}
}
func (iterator *runtimeIterator) Drain() {}

type runtimeMessage struct {
	jsapi.Msg
	header         nats.Header
	metadata       *jsapi.MsgMetadata
	metadataErr    error
	data           []byte
	ackCalls       atomic.Int32
	doubleAckCalls atomic.Int32
	nakCalls       atomic.Int32
	nakDelay       time.Duration
	nakErr         error
	ackErr         error
	progressCalls  atomic.Int32
	progressErr    error
	progressSignal chan struct{}
}

func (message *runtimeMessage) Metadata() (*jsapi.MsgMetadata, error) {
	return message.metadata, message.metadataErr
}
func (message *runtimeMessage) Data() []byte         { return message.data }
func (message *runtimeMessage) Headers() nats.Header { return message.header }
func (message *runtimeMessage) Subject() string      { return "jobs.evaluate" }
func (message *runtimeMessage) Ack() error {
	message.ackCalls.Add(1)
	return message.ackErr
}
func (message *runtimeMessage) DoubleAck(context.Context) error {
	message.doubleAckCalls.Add(1)
	return nil
}
func (message *runtimeMessage) NakWithDelay(delay time.Duration) error {
	message.nakCalls.Add(1)
	message.nakDelay = delay
	return message.nakErr
}
func (message *runtimeMessage) InProgress() error {
	message.progressCalls.Add(1)
	if message.progressSignal != nil {
		select {
		case message.progressSignal <- struct{}{}:
		default:
		}
	}
	return message.progressErr
}

func TestConsumerSettlementAcksOnlyAfterDurableDeadLetter(t *testing.T) {
	cause := errors.New("handler failed")
	instance := &Consumer{
		config: ConsumerConfig{RetryDelay: time.Second},
		errors: make(chan error, 2),
	}
	message := &runtimeMessage{}
	item := delivery{message: message, value: consumer.Message{ID: "stable-1"}}

	instance.settle(context.Background(), item, consumer.Result{Outcome: consumer.DeadLetter, Err: cause}, func(context.Context, consumer.Message, error) error {
		return nil
	})
	if message.ackCalls.Load() != 1 || message.nakCalls.Load() != 0 {
		t.Fatalf("durable dead-letter settlement: ack=%d nak=%d", message.ackCalls.Load(), message.nakCalls.Load())
	}

	message = &runtimeMessage{}
	item.message = message
	instance.settle(context.Background(), item, consumer.Result{Outcome: consumer.DeadLetter, Err: cause}, func(context.Context, consumer.Message, error) error {
		return cause
	})
	if message.ackCalls.Load() != 0 || message.nakCalls.Load() != 1 || message.nakDelay != time.Second {
		t.Fatalf("failed dead-letter settlement: ack=%d nak=%d delay=%s", message.ackCalls.Load(), message.nakCalls.Load(), message.nakDelay)
	}
}

func TestConsumerRunReportsIteratorFailureAndStopsRetryingAfterShutdown(t *testing.T) {
	want := errors.New("iterator disconnected")
	ctx, cancel := context.WithCancel(context.Background())
	iterator := &runtimeIterator{nextErr: want, onStop: cancel}
	pull := &runtimePullConsumer{iterator: iterator}
	instance := &Consumer{
		cancelAll: cancel, done: make(chan struct{}), errors: make(chan error, 1),
		config: ConsumerConfig{
			BatchSize: 1, FetchWait: time.Second, RetryDelay: time.Millisecond,
			ProgressInterval: time.Second,
		},
	}
	processor, err := consumer.New(func(context.Context, consumer.Message) (consumer.Outcome, error) {
		return consumer.Success, nil
	}, consumer.WithWorkers(1), consumer.WithQueueCapacity(1))
	if err != nil {
		t.Fatal(err)
	}
	go instance.run(ctx, ctx, pull, processor, nil)
	select {
	case <-instance.done:
	case <-time.After(time.Second):
		t.Fatal("run did not stop after the pull context was canceled")
	}
	if !iterator.stopped.Load() {
		t.Fatal("failed iterator was not stopped")
	}
	if got := <-instance.errors; !errors.Is(got, want) {
		t.Fatalf("reported error = %v, want %v", got, want)
	}
}

func TestConsumerRetryDelayUsesRequestedDelayOrBoundedRedeliveryBackoff(t *testing.T) {
	instance := &Consumer{config: ConsumerConfig{RetryDelay: 2 * time.Second}}
	message := consumer.Message{Headers: []consumer.Header{{Key: deliveryAttemptHeader, Value: []byte("4")}}}
	if got := instance.retryDelay(message); got != 16*time.Second {
		t.Fatalf("retryDelay() = %s, want 16s", got)
	}
	message.Headers[0].Value = []byte("4294967295")
	if got := instance.retryDelay(message); got != time.Minute {
		t.Fatalf("retryDelay() = %s, want capped 1m", got)
	}
	message.Headers[0].Value = []byte("invalid")
	if got := instance.retryDelay(message); got != 2*time.Second {
		t.Fatalf("retryDelay() = %s, want configured delay", got)
	}
	if got := instance.retryWait(); got != 2*time.Second {
		t.Fatalf("retryWait() = %s, want configured delay", got)
	}
	instance.config.RetryDelay = 0
	if got := instance.retryWait(); got != defaultPullRetryWait {
		t.Fatalf("retryWait() = %s, want bounded default", got)
	}
}

func TestConvertMessagePreservesBrokerIdentityAndRejectsMalformedKey(t *testing.T) {
	message := &runtimeMessage{
		header: nats.Header{
			jsapi.MsgIDHeader: {"job-42"},
			"X-Request-Id":    {"request-1"},
			messageKeyHeader:  {"a2V5"},
		},
		metadata: &jsapi.MsgMetadata{
			Stream: "JOBS", Sequence: jsapi.SequencePair{Stream: 42},
			NumDelivered: 3, Timestamp: time.Unix(1, 0),
		},
		data: []byte("payload"),
	}
	converted, err := convertMessage(message)
	if err != nil {
		t.Fatalf("convertMessage() error = %v", err)
	}
	if converted.ID != "job-42" || converted.Stream != "JOBS" || converted.Topic != "jobs.evaluate" || string(converted.Key) != "key" {
		t.Fatalf("message identity not preserved: %#v", converted)
	}
	if string(converted.Value) != "payload" || !converted.Timestamp.Equal(time.Unix(1, 0)) {
		t.Fatalf("message payload not preserved: %#v", converted)
	}
	if headerValue(converted.Headers, deliveryAttemptHeader) != "3" || headerValue(converted.Headers, correlationIDHeader) != "request-1" {
		t.Fatalf("delivery metadata not mapped: %#v", converted.Headers)
	}

	message.header.Set(messageKeyHeader, "!")
	if _, err := convertMessage(message); err == nil {
		t.Fatal("convertMessage() accepted malformed message key")
	}
	message.header.Del(messageKeyHeader)
	message.metadataErr = errors.New("metadata unavailable")
	if _, err := convertMessage(message); err == nil {
		t.Fatal("convertMessage() ignored metadata failure")
	}
	message.metadataErr = nil
	message.header.Del(jsapi.MsgIDHeader)
	message.metadata.NumDelivered = 0
	converted, err = convertMessage(message)
	if err != nil {
		t.Fatalf("convertMessage() without producer ID error = %v", err)
	}
	if converted.ID != "JOBS:42" || headerValue(converted.Headers, deliveryAttemptHeader) != "" {
		t.Fatalf("broker identity fallback = %#v", converted)
	}
}

func TestConsumerProgressExtendsPendingMessagesUntilBatchCompletes(t *testing.T) {
	instance := &Consumer{config: ConsumerConfig{ProgressInterval: time.Millisecond}, errors: make(chan error, 1)}
	progressed := make(chan struct{}, 1)
	message := &runtimeMessage{progressSignal: progressed}
	stop := instance.progress([]delivery{{message: message}})
	select {
	case <-progressed:
	case <-time.After(time.Second):
		stop()
		t.Fatal("long-running delivery was not extended before the deadline")
	}
	stop()
	if got := message.progressCalls.Load(); got == 0 {
		t.Fatal("long-running delivery was not extended")
	}
}

func headerValue(headers []consumer.Header, key string) string {
	for _, header := range headers {
		if header.Key == key {
			return string(header.Value)
		}
	}
	return ""
}

func TestConsumerShutdownCancelsWorkOnlyWhenDrainDeadlineExpires(t *testing.T) {
	started := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	message := &runtimeMessage{metadata: &jsapi.MsgMetadata{Stream: "JOBS", Sequence: jsapi.SequencePair{Stream: 1}}}
	iterator := &runtimeIterator{messages: []jsapi.Msg{message}}
	worker, err := (&Client{api: &runtimeJetStream{consumer: &runtimePullConsumer{iterator: iterator}}}).Consume(ctx, ConsumerConfig{
		Stream: "JOBS", Durable: "worker", Workers: 1, QueueCapacity: 1, BatchSize: 1,
		FetchWait: time.Second, RetryDelay: time.Millisecond, ProgressInterval: time.Second,
	}, func(ctx context.Context, _ consumer.Message) (consumer.Outcome, error) {
		close(started)
		<-ctx.Done()
		return consumer.Retry, ctx.Err()
	}, nil)
	if err != nil {
		t.Fatalf("Consume() error = %v", err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		cancel()
		t.Fatal("handler did not start")
	}
	shutdownCtx, stop := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer stop()
	if err := worker.Shutdown(shutdownCtx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Shutdown() error = %v, want deadline exceeded", err)
	}
	select {
	case <-worker.done:
	case <-time.After(time.Second):
		t.Fatal("consumer did not finish after cancellation")
	}
	cancel()
	if message.nakCalls.Load() != 1 {
		t.Fatalf("unsettled work was not returned for redelivery: NAK calls=%d", message.nakCalls.Load())
	}
}

func TestConsumeRejectsInvalidSetupBeforeStartingRuntime(t *testing.T) {
	client := &Client{api: &runtimeJetStream{}}
	if _, err := client.Consume(context.Background(), ConsumerConfig{}, func(context.Context, consumer.Message) (consumer.Outcome, error) {
		return consumer.Success, nil
	}, nil); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("invalid config error = %v", err)
	}
	valid := ConsumerConfig{
		Stream: "JOBS", Durable: "worker", Workers: 1, QueueCapacity: 1, BatchSize: 1,
		FetchWait: time.Second, RetryDelay: time.Second, ProgressInterval: time.Second,
	}
	if _, err := client.Consume(context.Background(), valid, nil, nil); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("nil handler error = %v", err)
	}
	client.closed.Store(true)
	if _, err := client.Consume(context.Background(), valid, func(context.Context, consumer.Message) (consumer.Outcome, error) {
		return consumer.Success, nil
	}, nil); !errors.Is(err, ErrClientClosed) {
		t.Fatalf("closed client error = %v", err)
	}
	client.closed.Store(false)
	client.api = &runtimeJetStream{err: errors.New("durable not found")}
	if _, err := client.Consume(context.Background(), valid, func(context.Context, consumer.Message) (consumer.Outcome, error) {
		return consumer.Success, nil
	}, nil); err == nil {
		t.Fatal("missing durable did not fail consumer setup")
	}
}

func TestNextBatchBoundsSizeAndGathersWithinConfiguredWindow(t *testing.T) {
	first := &runtimeMessage{}
	second := &runtimeMessage{}
	instance := &Consumer{config: ConsumerConfig{BatchSize: 2, FetchWait: time.Second}}
	iterator := &runtimeIterator{messages: []jsapi.Msg{first, second}}
	batch, err := instance.nextBatch(context.Background(), iterator)
	if err != nil {
		t.Fatalf("nextBatch() error = %v", err)
	}
	if len(batch) != 2 || batch[0] != first || batch[1] != second {
		t.Fatalf("nextBatch() = %#v, want both buffered messages", batch)
	}

	instance.config.BatchSize = 3
	instance.config.BatchWait = time.Millisecond
	iterator = &runtimeIterator{messages: []jsapi.Msg{first, second}}
	batch, err = instance.nextBatch(context.Background(), iterator)
	if !errors.Is(err, nats.ErrTimeout) || len(batch) != 2 {
		t.Fatalf("batch gathering should preserve buffered messages after iterator timeout: len=%d err=%v", len(batch), err)
	}
}

func TestNextBatchTreatsIdleTimeoutAsNoWorkAndPropagatesShutdown(t *testing.T) {
	instance := &Consumer{config: ConsumerConfig{BatchSize: 1, FetchWait: time.Second}}
	iterator := &runtimeIterator{nextErr: context.DeadlineExceeded}
	if batch, err := instance.nextBatch(context.Background(), iterator); err != nil || len(batch) != 0 {
		t.Fatalf("idle nextBatch() = %#v, %v; want no work and no error", batch, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	iterator = &runtimeIterator{nextErr: context.Canceled}
	if batch, err := instance.nextBatch(ctx, iterator); !errors.Is(err, context.Canceled) || len(batch) != 0 {
		t.Fatalf("canceled nextBatch() = %#v, %v; want cancellation", batch, err)
	}
}

func TestWaitHonorsCancellationAndRetryDelay(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if wait(ctx, time.Second) {
		t.Fatal("wait continued after cancellation")
	}
	if !wait(context.Background(), 0) {
		t.Fatal("zero delay should return without waiting")
	}
	if !wait(context.Background(), time.Millisecond) {
		t.Fatal("elapsed retry delay should permit another attempt")
	}
}

func TestConsumerRetrySettlementUsesRequestedDelay(t *testing.T) {
	instance := &Consumer{config: ConsumerConfig{RetryDelay: time.Second}, errors: make(chan error, 1)}
	message := &runtimeMessage{}
	cause := errors.New("dependency unavailable")
	delay := 7 * time.Second
	instance.settle(context.Background(), delivery{message: message, value: consumer.Message{}}, consumer.Result{
		Outcome: consumer.Retry, Err: consumer.RetryIn(cause, delay),
	}, nil)
	if message.nakCalls.Load() != 1 || message.nakDelay != delay {
		t.Fatalf("retry settlement used NAK delay %s (calls=%d), want %s", message.nakDelay, message.nakCalls.Load(), delay)
	}
}

func TestProcessBatchRetriesMalformedMessagesAndSettlesValidMessages(t *testing.T) {
	want := errors.New("bad metadata")
	bad := &runtimeMessage{metadataErr: want}
	good := &runtimeMessage{metadata: &jsapi.MsgMetadata{Stream: "JOBS", Sequence: jsapi.SequencePair{Stream: 2}}}
	instance := &Consumer{
		config: ConsumerConfig{BatchSize: 2, RetryDelay: time.Second, ProgressInterval: time.Second},
		errors: make(chan error, 2),
	}
	var handled atomic.Int32
	processor, err := consumer.New(func(context.Context, consumer.Message) (consumer.Outcome, error) {
		handled.Add(1)
		return consumer.Success, nil
	}, consumer.WithWorkers(1), consumer.WithQueueCapacity(2))
	if err != nil {
		t.Fatal(err)
	}
	if err := instance.processBatch(context.Background(), []jsapi.Msg{bad, good}, processor, nil); err != nil {
		t.Fatalf("processBatch() error = %v", err)
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := processor.Shutdown(shutdownCtx); err != nil {
		t.Fatalf("processor shutdown error = %v", err)
	}
	if handled.Load() != 1 || bad.nakCalls.Load() != 1 || good.ackCalls.Load() != 1 {
		t.Fatalf("handled=%d malformed NAK=%d valid ACK=%d", handled.Load(), bad.nakCalls.Load(), good.ackCalls.Load())
	}
	if got := <-instance.errors; !errors.Is(got, want) {
		t.Fatalf("reported decode error = %v, want %v", got, want)
	}
}

func TestConsumerReportsAcknowledgementAndHeartbeatErrors(t *testing.T) {
	want := errors.New("nats write failed")
	instance := &Consumer{config: ConsumerConfig{ProgressInterval: time.Millisecond}, errors: make(chan error, 4)}
	progressed := make(chan struct{}, 1)
	message := &runtimeMessage{ackErr: want, progressErr: want, progressSignal: progressed}
	instance.settle(context.Background(), delivery{message: message}, consumer.Result{Outcome: consumer.Success}, nil)
	stop := instance.progress([]delivery{{message: message}})
	select {
	case <-progressed:
	case <-time.After(time.Second):
		stop()
		t.Fatal("heartbeat failure was not reported before the deadline")
	}
	stop()
	if message.ackCalls.Load() != 1 || message.progressCalls.Load() == 0 {
		t.Fatalf("ack/progress calls = %d/%d", message.ackCalls.Load(), message.progressCalls.Load())
	}
	if len(instance.errors) < 2 {
		t.Fatalf("reported errors = %d, want ack and heartbeat failures", len(instance.errors))
	}
}

func TestConsumerReportsNackFailureWhenDeadLetterCannotBePublished(t *testing.T) {
	want := errors.New("NATS write failed")
	instance := &Consumer{config: ConsumerConfig{RetryDelay: time.Second}, errors: make(chan error, 1)}
	message := &runtimeMessage{nakErr: want}
	instance.settle(context.Background(), delivery{message: message}, consumer.Result{
		Outcome: consumer.DeadLetter, Err: errors.New("invalid message"),
	}, nil)
	if message.ackCalls.Load() != 0 || message.nakCalls.Load() != 1 || message.nakDelay != time.Second {
		t.Fatalf("unavailable dead-letter route settlement: ack=%d nak=%d delay=%s", message.ackCalls.Load(), message.nakCalls.Load(), message.nakDelay)
	}
	if got := <-instance.errors; !errors.Is(got, want) {
		t.Fatalf("reported NAK error = %v, want %v", got, want)
	}
}

func TestConsumerErrorHandlerAndErrorBufferRemainBounded(t *testing.T) {
	var calls atomic.Int32
	instance := &Consumer{config: ConsumerConfig{ErrorHandler: func(error) { calls.Add(1) }}, errors: make(chan error, 1)}
	instance.report(errors.New("first"))
	instance.report(errors.New("second"))
	if calls.Load() != 2 || len(instance.errors) != 1 {
		t.Fatalf("observer calls=%d buffered errors=%d", calls.Load(), len(instance.errors))
	}
	if received := <-instance.Errors(); received == nil || len(instance.errors) != 0 {
		t.Fatalf("Errors() did not expose queued failure: %v", received)
	}
}
