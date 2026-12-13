package jetstreamoutbox

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/huynhanx03/go-common/pkg/mq/consumer"
	mqjetstream "github.com/huynhanx03/go-common/pkg/mq/jetstream"
	"github.com/huynhanx03/go-common/pkg/mq/outbox"
)

type publisherStub struct {
	subject string
	message consumer.Message
	ack     mqjetstream.PublishAck
	err     error
}

func (stub *publisherStub) Publish(_ context.Context, subject string, message consumer.Message) (mqjetstream.PublishAck, error) {
	stub.subject, stub.message = subject, message
	return stub.ack, stub.err
}

func TestPublisherRoutesCommittedOutboxMessageWithStableIdentity(t *testing.T) {
	client := &publisherStub{ack: mqjetstream.PublishAck{Reference: "JUDGIFY_EVENTS:7"}}
	publisher, err := NewPublisher(client, map[string]string{"submission.queued.v1": "judgify.submission.queued"})
	if err != nil {
		t.Fatal(err)
	}
	message := outbox.Message{
		ID: "event-7", Destination: "submission.queued.v1", Key: []byte("submission-2"), Payload: []byte(`{"id":2}`),
		Metadata: outbox.Metadata{CorrelationID: "request-9", Attributes: []outbox.Attribute{{Key: "tenant_id", Value: "tenant-1"}}},
	}
	ack, err := publisher.Publish(context.Background(), message)
	if err != nil {
		t.Fatal(err)
	}
	if ack.Reference != client.ack.Reference || client.subject != "judgify.submission.queued" {
		t.Fatalf("route/ack = %q, %q", client.subject, ack.Reference)
	}
	if client.message.ID != message.ID || string(client.message.Key) != string(message.Key) || string(client.message.Value) != string(message.Payload) {
		t.Fatalf("message identity or data changed: %#v", client.message)
	}
	if got := header(client.message.Headers, "X-Request-ID"); got != message.Metadata.CorrelationID {
		t.Fatalf("request ID = %q", got)
	}
	if got := header(client.message.Headers, "tenant_id"); got != "tenant-1" {
		t.Fatalf("tenant header = %q", got)
	}
}

func TestPublisherRejectsUnknownRouteWithoutPublishing(t *testing.T) {
	client := &publisherStub{}
	publisher, err := NewPublisher(client, map[string]string{"known": "events.known"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = publisher.Publish(context.Background(), outbox.Message{ID: "event-1", Destination: "unknown"})
	var publishErr *outbox.PublishError
	if !errors.As(err, &publishErr) || publishErr.Retryable || client.subject != "" {
		t.Fatalf("unknown route error = %v, published subject = %q", err, client.subject)
	}
}

func TestPublisherMarksBrokerErrorsAmbiguousForStableOutboxReplay(t *testing.T) {
	client := &publisherStub{err: errors.New("connection lost after publish")}
	publisher, err := NewPublisher(client, map[string]string{"route": "events.route"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = publisher.Publish(context.Background(), outbox.Message{ID: "event-9", Destination: "route"})
	var publishErr *outbox.PublishError
	if !errors.As(err, &publishErr) || !publishErr.Retryable || !publishErr.Ambiguous {
		t.Fatalf("broker error classification = %#v", publishErr)
	}
}

func TestPublisherRejectsInvalidRouteConfigurationBeforeRuntime(t *testing.T) {
	client := &publisherStub{}
	invalidRoutes := []map[string]string{
		nil,
		{},
		{"": "events.created"},
		{"route": ""},
		{"route": "events.*"},
		{"route": "events..created"},
		{strings.Repeat("d", maximumDestination+1): "events.created"},
	}
	for index, routes := range invalidRoutes {
		if _, err := NewPublisher(client, routes); !errors.Is(err, ErrInvalidRoutes) {
			t.Errorf("NewPublisher() case %d error = %v, want invalid routes", index, err)
		}
	}
	tooManyRoutes := make(map[string]string, maximumRoutes+1)
	for index := range maximumRoutes + 1 {
		tooManyRoutes["route."+strings.Repeat("x", index+1)] = "events.created"
	}
	if _, err := NewPublisher(client, tooManyRoutes); !errors.Is(err, ErrInvalidRoutes) {
		t.Fatalf("NewPublisher() with too many routes error = %v", err)
	}
	if client.subject != "" {
		t.Fatalf("invalid configuration published to %q", client.subject)
	}
}

func TestPublisherRejectsMalformedOutboxEnvelopeAsPermanent(t *testing.T) {
	client := &publisherStub{}
	publisher, err := NewPublisher(client, map[string]string{"route": "events.created"})
	if err != nil {
		t.Fatal(err)
	}
	valid := outbox.Message{ID: "event-1", Destination: "route"}
	invalid := map[string]outbox.Message{
		"missing ID":       {Destination: "route"},
		"oversized ID":     {ID: strings.Repeat("i", maximumMessageID+1), Destination: "route"},
		"invalid UTF-8 ID": {ID: string([]byte{0xff}), Destination: "route"},
		"invalid request ID": {
			ID: "event-1", Destination: "route", Metadata: outbox.Metadata{CorrelationID: "contains space"},
		},
		"too many attributes": {
			ID: "event-1", Destination: "route", Metadata: outbox.Metadata{Attributes: repeatedAttributes(maximumAttributes + 1)},
		},
		"invalid attribute key": {
			ID: "event-1", Destination: "route", Metadata: outbox.Metadata{Attributes: []outbox.Attribute{{Key: "bad key", Value: "value"}}},
		},
		"invalid attribute value": {
			ID: "event-1", Destination: "route", Metadata: outbox.Metadata{Attributes: []outbox.Attribute{{Key: "tenant", Value: "bad\nvalue"}}},
		},
		"reserved transport header": {
			ID: "event-1", Destination: "route", Metadata: outbox.Metadata{Attributes: []outbox.Attribute{{Key: "Nats-Msg-Id", Value: "replacement"}}},
		},
	}
	for name, message := range invalid {
		t.Run(name, func(t *testing.T) {
			message.Destination = "route"
			_, err := publisher.Publish(context.Background(), message)
			var publishErr *outbox.PublishError
			if !errors.As(err, &publishErr) || publishErr.Retryable {
				t.Fatalf("Publish() error = %#v, want permanent PublishError", err)
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := publisher.Publish(ctx, valid); !errors.Is(err, context.Canceled) {
		t.Fatalf("Publish(canceled) error = %v", err)
	}
	if client.subject != "" {
		t.Fatalf("invalid envelope reached NATS subject %q", client.subject)
	}
}

func repeatedAttributes(count int) []outbox.Attribute {
	attributes := make([]outbox.Attribute, count)
	for index := range attributes {
		attributes[index] = outbox.Attribute{Key: "key", Value: "value"}
	}
	return attributes
}

func header(headers []consumer.Header, key string) string {
	for _, item := range headers {
		if item.Key == key {
			return string(item.Value)
		}
	}
	return ""
}
