package jetstream

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/nats-io/nats.go"
	jsapi "github.com/nats-io/nats.go/jetstream"
)

type connection interface {
	FlushWithContext(context.Context) error
	Drain() error
	Close()
}

// Client owns one NATS connection and its JetStream API handle. Streams and
// durable consumers must be provisioned by infrastructure, not application code.
type Client struct {
	connection connection
	api        jsapi.JetStream
	closed     atomic.Bool
	shutdown   sync.Once
	done       chan struct{}
	closeErr   error
}

func NewClient(config Config) (*Client, error) {
	if err := config.validate(); err != nil {
		return nil, err
	}
	connection, err := nats.Connect(strings.Join(config.URLs, ","), connectionOptions(config)...)
	if err != nil {
		return nil, err
	}
	api, err := jsapi.New(connection)
	if err != nil {
		connection.Close()
		return nil, err
	}
	return &Client{connection: connection, api: api, done: make(chan struct{})}, nil
}

// Check flushes a protocol ping and confirms the connection can reach NATS.
func (client *Client) Check(ctx context.Context) error {
	if ctx == nil || client.closed.Load() {
		return ErrClientUnavailable
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return client.connection.FlushWithContext(ctx)
}

// ConsumerStats reports the server-side backlog for an existing durable.
type ConsumerStats struct {
	Pending     uint64
	AckPending  int
	Redelivered int
}

// StreamStats reports bounded storage counters for an existing stream.
type StreamStats struct {
	Messages  uint64
	Bytes     uint64
	Consumers int
}

// ConsumerStats reads bounded broker counters without exposing message data.
func (client *Client) ConsumerStats(ctx context.Context, stream, durable string) (ConsumerStats, error) {
	if ctx == nil || !validName(stream) || !validName(durable) || client.closed.Load() {
		return ConsumerStats{}, ErrClientUnavailable
	}
	consumer, err := client.api.Consumer(ctx, stream, durable)
	if err != nil {
		return ConsumerStats{}, err
	}
	info, err := consumer.Info(ctx)
	if err != nil {
		return ConsumerStats{}, err
	}
	return ConsumerStats{
		Pending: info.NumPending, AckPending: info.NumAckPending,
		Redelivered: info.NumRedelivered,
	}, nil
}

// StreamStats reads storage counters without exposing stream messages.
func (client *Client) StreamStats(ctx context.Context, stream string) (StreamStats, error) {
	if ctx == nil || !validName(stream) || client.closed.Load() {
		return StreamStats{}, ErrClientUnavailable
	}
	current, err := client.api.Stream(ctx, stream)
	if err != nil {
		return StreamStats{}, err
	}
	info, err := current.Info(ctx)
	if err != nil {
		return StreamStats{}, err
	}
	return StreamStats{
		Messages: info.State.Msgs, Bytes: info.State.Bytes, Consumers: info.State.Consumers,
	}, nil
}

// Shutdown drains outstanding NATS publications before closing the connection.
// If the context expires, the connection is closed to bound shutdown time.
func (client *Client) Shutdown(ctx context.Context) error {
	client.closed.Store(true)
	client.shutdown.Do(func() {
		go func() {
			client.closeErr = client.connection.Drain()
			close(client.done)
		}()
	})
	select {
	case <-client.done:
		return client.closeErr
	case <-ctx.Done():
		client.connection.Close()
		<-client.done
		return ctx.Err()
	}
}
