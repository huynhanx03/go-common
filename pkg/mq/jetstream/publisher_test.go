package jetstream

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/huynhanx03/go-common/pkg/mq/consumer"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

type publisherStub struct {
	ctx   context.Context
	msg   *nats.Msg
	ack   *jetstream.PubAck
	err   error
	calls atomic.Int32
}

func (stub *publisherStub) PublishMsg(ctx context.Context, message *nats.Msg, _ ...jetstream.PublishOpt) (*jetstream.PubAck, error) {
	stub.calls.Add(1)
	stub.ctx, stub.msg = ctx, message
	return stub.ack, stub.err
}

func TestPublisherRejectsInvalidEnvelopeBeforeCallingNATS(t *testing.T) {
	stub := &publisherStub{ack: &jetstream.PubAck{Stream: "events", Sequence: 1}}
	client := &publisher{client: stub}
	valid := consumer.Message{ID: "event-1", Topic: "events.created", Value: []byte("payload")}
	invalid := map[string]consumer.Message{
		"subject wildcard": {ID: "event-1", Topic: "events.*"},
		"topic mismatch":   {ID: "event-1", Topic: "events.deleted"},
		"invalid ID":       {ID: " has space", Topic: "events.created"},
		"reserved ID": {
			ID: "event-1", Topic: "events.created",
			Headers: []consumer.Header{{Key: jetstream.MsgIDHeader, Value: []byte("replacement")}},
		},
		"invalid header name": {
			ID: "event-1", Topic: "events.created",
			Headers: []consumer.Header{{Key: "bad header", Value: []byte("value")}},
		},
		"control header value": {
			ID: "event-1", Topic: "events.created",
			Headers: []consumer.Header{{Key: "traceparent", Value: []byte("bad\nvalue")}},
		},
		"oversized key": {ID: "event-1", Topic: "events.created", Key: []byte(strings.Repeat("k", maximumMessageKey+1))},
		"too many headers": {
			ID: "event-1", Topic: "events.created",
			Headers: repeatedHeaders(maximumHeaders + 1),
		},
		"oversized header block": {
			ID: "event-1", Topic: "events.created",
			Headers: []consumer.Header{
				{Key: "first", Value: []byte(strings.Repeat("a", maximumHeaderValue))},
				{Key: "second", Value: []byte(strings.Repeat("b", maximumHeaderValue))},
				{Key: "third", Value: []byte(strings.Repeat("c", maximumHeaderValue))},
				{Key: "fourth", Value: []byte(strings.Repeat("d", maximumHeaderValue))},
				{Key: "fifth", Value: []byte(strings.Repeat("e", maximumHeaderValue))},
			},
		},
		"invalid UTF-8 header value": {
			ID: "event-1", Topic: "events.created",
			Headers: []consumer.Header{{Key: "traceparent", Value: []byte{0xff}}},
		},
		"oversized header value": {
			ID: "event-1", Topic: "events.created",
			Headers: []consumer.Header{{Key: "traceparent", Value: []byte(strings.Repeat("a", maximumHeaderValue+1))}},
		},
	}
	for name, message := range invalid {
		t.Run(name, func(t *testing.T) {
			if _, err := client.Publish(context.Background(), "events.created", message); !errors.Is(err, ErrInvalidMessage) {
				t.Fatalf("Publish() error = %v, want ErrInvalidMessage", err)
			}
		})
	}
	if _, err := client.Publish(nil, "events.created", valid); !errors.Is(err, ErrInvalidMessage) {
		t.Fatalf("Publish(nil context) error = %v", err)
	}
	for _, subject := range []string{"", "events..created", "events. has-space", strings.Repeat("a", maximumSubjectLength+1)} {
		if _, err := client.Publish(context.Background(), subject, consumer.Message{ID: "event-1"}); !errors.Is(err, ErrInvalidMessage) {
			t.Errorf("Publish(subject=%q) error = %v, want ErrInvalidMessage", subject, err)
		}
	}
	if stub.calls.Load() != 0 {
		t.Fatalf("NATS publish calls = %d, want no call for invalid input", stub.calls.Load())
	}
}

func repeatedHeaders(count int) []consumer.Header {
	headers := make([]consumer.Header, count)
	for index := range headers {
		headers[index] = consumer.Header{Key: "trace", Value: []byte("value")}
	}
	return headers
}

func TestPublisherRequiresServerAcknowledgement(t *testing.T) {
	client := &publisher{client: &publisherStub{}}
	_, err := client.Publish(context.Background(), "events.created", consumer.Message{Topic: "events.created"})
	if !errors.Is(err, ErrMissingAcknowledgement) {
		t.Fatalf("Publish() error = %v, want missing acknowledgement", err)
	}
}

func TestPublisherUsesStableIDAndPreservesMessage(t *testing.T) {
	stub := &publisherStub{ack: &jetstream.PubAck{Stream: "events", Sequence: 41}}
	publisher := &publisher{client: stub}
	ctx := context.Background()
	message := consumer.Message{
		ID: "event-123", Topic: "events.created", Key: []byte("account-7"), Value: []byte(`{"ok":true}`),
		Headers: []consumer.Header{{Key: "traceparent", Value: []byte("00-abc-def-01")}},
	}

	ack, err := publisher.Publish(ctx, message.Topic, message)
	if err != nil {
		t.Fatal(err)
	}
	if ack.Reference != "events:41" {
		t.Fatalf("reference = %q", ack.Reference)
	}
	if stub.ctx != ctx || stub.msg.Subject != message.Topic || string(stub.msg.Data) != string(message.Value) {
		t.Fatalf("publish did not preserve context/subject/payload: %#v", stub.msg)
	}
	if got := stub.msg.Header.Get(jetstream.MsgIDHeader); got != message.ID {
		t.Fatalf("stable message ID = %q", got)
	}
	if got := stub.msg.Header.Get("traceparent"); got != "00-abc-def-01" {
		t.Fatalf("trace header = %q", got)
	}
	if got, err := base64.RawURLEncoding.DecodeString(stub.msg.Header.Get(messageKeyHeader)); err != nil || string(got) != string(message.Key) {
		t.Fatalf("message key = %q, err = %v", got, err)
	}
}

func TestPublisherReturnsPublishFailure(t *testing.T) {
	want := errors.New("nats unavailable")
	publisher := &publisher{client: &publisherStub{err: want}}
	message := consumer.Message{ID: "event-1", Topic: "events.created"}
	_, err := publisher.Publish(context.Background(), message.Topic, message)
	if !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
}
