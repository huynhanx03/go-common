package jetstream

import (
	"context"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/huynhanx03/go-common/pkg/logger"
	"github.com/huynhanx03/go-common/pkg/mq/consumer"
	"github.com/nats-io/nats.go"
	jsapi "github.com/nats-io/nats.go/jetstream"
)

const (
	messageIDHeader       = "message-id"
	deliveryAttemptHeader = "delivery-attempt"
	correlationIDHeader   = "go-common.correlation-id"
)

// ConsumerConfig binds to an existing durable pull consumer and bounds the
// amount of work buffered in this process. BatchWait is the maximum time spent
// gathering an available batch after its first message. Provision MaxAckPending
// in NATS at least as high as BatchSize and configure ProgressInterval below
// the durable consumer's AckWait.
type ConsumerConfig struct {
	Stream        string
	Durable       string
	Workers       int
	QueueCapacity int
	BatchSize     int
	MaxBytes      int
	FetchWait     time.Duration
	// BatchWait bounds how long messages are gathered after the first arrives.
	BatchWait        time.Duration
	RetryDelay       time.Duration
	ProgressInterval time.Duration
	OrderingKey      func(consumer.Message) string
	ErrorHandler     func(error)
}

func (config ConsumerConfig) Validate() error {
	if !validName(config.Stream) || !validName(config.Durable) ||
		config.Workers < 1 || config.Workers > maximumWorkers ||
		config.QueueCapacity < 1 || config.QueueCapacity > maximumQueueSize ||
		config.BatchSize < 1 || config.BatchSize > maximumBatchSize ||
		config.BatchSize > config.Workers+config.QueueCapacity ||
		config.MaxBytes < 0 || config.FetchWait <= 0 || config.BatchWait < 0 ||
		config.RetryDelay < 0 || config.ProgressInterval <= 0 {
		return ErrInvalidConfig
	}
	return nil
}

type pullSource interface {
	Messages(...jsapi.PullMessagesOpt) (jsapi.MessagesContext, error)
}

type messageIterator interface {
	Next(...jsapi.NextOpt) (jsapi.Msg, error)
	Stop()
}

// Consumer owns one pull loop and its bounded processing runtime. The durable
// consumer and stream remain owned by NATS infrastructure.
type Consumer struct {
	cancelPull context.CancelFunc
	cancelAll  context.CancelFunc
	done       chan struct{}
	errors     chan error
	config     ConsumerConfig
}

// Consume binds a handler to an existing durable consumer and starts pulling.
// Handlers should commit durable effects before returning Success.
func (client *Client) Consume(
	ctx context.Context,
	config ConsumerConfig,
	handler consumer.Handler,
	deadLetter consumer.DeadLetterHandler,
	middlewares ...consumer.Middleware,
) (*Consumer, error) {
	if err := config.Validate(); err != nil || handler == nil {
		return nil, ErrInvalidConfig
	}
	if client.closed.Load() {
		return nil, ErrClientClosed
	}
	queue, err := client.api.Consumer(ctx, config.Stream, config.Durable)
	if err != nil {
		return nil, err
	}
	runCtx, cancelAll := context.WithCancel(ctx)
	pullCtx, cancelPull := context.WithCancel(runCtx)
	wrapped := consumer.Chain(handler, middlewares...)
	processorOptions := []consumer.Option{
		consumer.WithWorkers(config.Workers),
		consumer.WithQueueCapacity(config.QueueCapacity),
		consumer.WithFullQueue(consumer.Block),
	}
	if config.OrderingKey == nil {
		processorOptions = append(processorOptions, consumer.WithUnordered())
	} else {
		processorOptions = append(processorOptions, consumer.WithOrdering(config.OrderingKey))
	}
	processor, err := consumer.New(func(ctx context.Context, message consumer.Message) (consumer.Outcome, error) {
		return wrapped(consumer.MessageContext(ctx, message), message)
	}, processorOptions...)
	if err != nil {
		cancelPull()
		cancelAll()
		return nil, err
	}
	instance := &Consumer{
		cancelPull: cancelPull, cancelAll: cancelAll, done: make(chan struct{}),
		errors: make(chan error, 16), config: config,
	}
	go instance.run(pullCtx, runCtx, queue, processor, deadLetter)
	return instance, nil
}

// Errors exposes background pull, handler settlement, and heartbeat failures.
// The channel has a bounded buffer; use ErrorHandler when every failure must be
// observed even if the consumer is temporarily not draining this channel.
func (instance *Consumer) Errors() <-chan error { return instance.errors }

// Shutdown stops new pulls and drains the current batch. On deadline it cancels
// active handlers so any unsettled messages can be redelivered by JetStream.
func (instance *Consumer) Shutdown(ctx context.Context) error {
	instance.cancelPull()
	select {
	case <-instance.done:
		return nil
	case <-ctx.Done():
		instance.cancelAll()
		return ctx.Err()
	}
}

func (instance *Consumer) run(
	pullCtx, runCtx context.Context,
	queue pullSource,
	processor *consumer.Runtime,
	deadLetter consumer.DeadLetterHandler,
) {
	defer close(instance.done)
	defer close(instance.errors)
	defer instance.cancelAll()
	defer processor.Shutdown(context.Background())
	var iterator messageIterator
	defer func() {
		if iterator != nil {
			iterator.Stop()
		}
	}()
	for pullCtx.Err() == nil {
		if iterator == nil {
			stream, err := queue.Messages(instance.pullOptions()...)
			if err != nil {
				instance.report(err)
				if !wait(pullCtx, instance.retryWait()) {
					return
				}
				continue
			}
			iterator = stream
		}
		messages, err := instance.nextBatch(pullCtx, iterator)
		if len(messages) > 0 {
			instance.processBatch(runCtx, messages, processor, deadLetter)
		}
		if pullCtx.Err() != nil {
			return
		}
		if err != nil {
			if !errors.Is(err, nats.ErrTimeout) && !errors.Is(err, jsapi.ErrNoMessages) {
				instance.report(err)
				iterator.Stop()
				iterator = nil
				if !wait(pullCtx, instance.retryWait()) {
					return
				}
			}
		}
	}
}

func (instance *Consumer) pullOptions() []jsapi.PullMessagesOpt {
	options := make([]jsapi.PullMessagesOpt, 0, 1)
	if instance.config.MaxBytes > 0 {
		options = append(options, jsapi.PullMaxMessagesWithBytesLimit(instance.config.BatchSize, instance.config.MaxBytes))
	} else {
		options = append(options, jsapi.PullMaxMessages(instance.config.BatchSize))
	}
	return options
}

func (instance *Consumer) nextBatch(ctx context.Context, iterator messageIterator) ([]jsapi.Msg, error) {
	waitCtx, cancel := context.WithTimeout(ctx, instance.config.FetchWait)
	message, err := iterator.Next(jsapi.NextContext(waitCtx))
	cancel()
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			return nil, nil
		}
		return nil, err
	}

	messages := []jsapi.Msg{message}
	if instance.config.BatchWait > 0 {
		batchCtx, cancelBatch := context.WithTimeout(ctx, instance.config.BatchWait)
		defer cancelBatch()
		for len(messages) < instance.config.BatchSize {
			message, err := iterator.Next(jsapi.NextContext(batchCtx))
			if err != nil {
				if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
					return messages, nil
				}
				return messages, err
			}
			messages = append(messages, message)
		}
		return messages, nil
	}

	for len(messages) < instance.config.BatchSize {
		message, err := iterator.Next(jsapi.NextMaxWait(time.Nanosecond))
		if errors.Is(err, nats.ErrTimeout) {
			return messages, nil
		}
		if err != nil {
			return messages, err
		}
		messages = append(messages, message)
	}
	return messages, nil
}

type delivery struct {
	message jsapi.Msg
	value   consumer.Message
}

func (instance *Consumer) processBatch(
	ctx context.Context,
	messages []jsapi.Msg,
	processor *consumer.Runtime,
	deadLetter consumer.DeadLetterHandler,
) error {
	deliveries := make([]delivery, 0, instance.config.BatchSize)
	values := make([]consumer.Message, 0, instance.config.BatchSize)
	for _, message := range messages {
		value, err := convertMessage(message)
		if err != nil {
			instance.report(err)
			if nakErr := message.NakWithDelay(instance.config.RetryDelay); nakErr != nil {
				instance.report(nakErr)
			}
			continue
		}
		deliveries = append(deliveries, delivery{message: message, value: value})
		values = append(values, value)
	}
	if len(deliveries) == 0 {
		return nil
	}
	stopProgress := instance.progress(deliveries)
	results := processor.Process(ctx, values)
	stopProgress()
	for index, result := range results {
		instance.settle(ctx, deliveries[index], result, deadLetter)
	}
	return nil
}

func convertMessage(message jsapi.Msg) (consumer.Message, error) {
	metadata, err := message.Metadata()
	if err != nil {
		return consumer.Message{}, err
	}
	headers := make([]consumer.Header, 0, len(message.Headers())+3)
	for key, values := range message.Headers() {
		if strings.EqualFold(key, logger.RequestIDHeader) {
			key = logger.RequestIDHeader
		}
		for _, value := range values {
			headers = append(headers, consumer.Header{Key: key, Value: []byte(value)})
		}
	}
	messageID := natsHeaderValue(message.Headers(), jsapi.MsgIDHeader)
	if messageID != "" {
		headers = append(headers, consumer.Header{Key: messageIDHeader, Value: []byte(messageID)})
	}
	if correlationID := natsHeaderValue(message.Headers(), logger.RequestIDHeader); correlationID != "" {
		headers = append(headers, consumer.Header{Key: correlationIDHeader, Value: []byte(correlationID)})
	}
	if metadata.NumDelivered > 0 {
		headers = append(headers, consumer.Header{Key: deliveryAttemptHeader, Value: []byte(strconv.FormatUint(metadata.NumDelivered, 10))})
	}
	id := messageID
	if id == "" {
		id = metadata.Stream + ":" + strconv.FormatUint(metadata.Sequence.Stream, 10)
	}
	encodedKey := natsHeaderValue(message.Headers(), messageKeyHeader)
	key, err := base64.RawURLEncoding.DecodeString(encodedKey)
	if err != nil && encodedKey != "" {
		return consumer.Message{}, err
	}
	return consumer.Message{
		ID: id, Topic: message.Subject(), Stream: metadata.Stream,
		Key: key, Value: message.Data(),
		Headers: headers, Timestamp: metadata.Timestamp,
	}, nil
}

func natsHeaderValue(headers nats.Header, key string) string {
	for name, values := range headers {
		if strings.EqualFold(name, key) && len(values) > 0 {
			return values[0]
		}
	}
	return ""
}

func (instance *Consumer) progress(deliveries []delivery) func() {
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(instance.config.ProgressInterval)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				for _, item := range deliveries {
					if err := item.message.InProgress(); err != nil {
						instance.report(err)
					}
				}
			}
		}
	}()
	return func() { close(stop); <-done }
}

func (instance *Consumer) settle(ctx context.Context, item delivery, result consumer.Result, deadLetter consumer.DeadLetterHandler) {
	if result.Outcome == consumer.Success && result.Err == nil {
		if err := item.message.Ack(); err != nil {
			instance.report(err)
		}
		return
	}
	if result.Outcome == consumer.DeadLetter && deadLetter != nil {
		if err := deadLetter(ctx, item.value, result.Err); err == nil {
			if ackErr := item.message.Ack(); ackErr != nil {
				instance.report(ackErr)
			}
			return
		} else {
			instance.report(err)
		}
	}
	delay, delayed := consumer.RetryDelay(result.Err)
	if !delayed {
		delay = instance.retryDelay(item.value)
	}
	if err := item.message.NakWithDelay(delay); err != nil {
		instance.report(err)
	}
}

func (instance *Consumer) retryDelay(message consumer.Message) time.Duration {
	for _, header := range message.Headers {
		if header.Key != deliveryAttemptHeader {
			continue
		}
		attempt, err := strconv.ParseUint(string(header.Value), 10, 32)
		if err == nil && attempt > 1 && instance.config.RetryDelay > 0 {
			delay := instance.config.RetryDelay
			for index := uint64(1); index < attempt && delay < time.Minute; index++ {
				delay *= 2
			}
			return min(delay, time.Minute)
		}
	}
	return instance.config.RetryDelay
}

func (instance *Consumer) retryWait() time.Duration {
	if instance.config.RetryDelay > 0 {
		return instance.config.RetryDelay
	}
	return defaultPullRetryWait
}

func (instance *Consumer) report(err error) {
	if instance.config.ErrorHandler != nil {
		instance.config.ErrorHandler(err)
	}
	select {
	case instance.errors <- err:
	default:
	}
}

func wait(ctx context.Context, delay time.Duration) bool {
	if delay <= 0 {
		select {
		case <-ctx.Done():
			return false
		default:
			return true
		}
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
