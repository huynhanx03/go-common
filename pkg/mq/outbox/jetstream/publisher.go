package jetstreamoutbox

import (
	"context"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/huynhanx03/go-common/pkg/logger"
	"github.com/huynhanx03/go-common/pkg/mq/consumer"
	mqjetstream "github.com/huynhanx03/go-common/pkg/mq/jetstream"
	"github.com/huynhanx03/go-common/pkg/mq/outbox"
)

const (
	maximumRoutes         = 1024
	maximumDestination    = 512
	maximumSubject        = 1024
	maximumMessageID      = 256
	maximumAttributes     = 16
	maximumAttributeKey   = 64
	maximumAttributeValue = 1024
	correlationHeader     = "go-common.correlation-id"
)

// MessagePublisher is the narrow publish capability needed by the adapter.
type MessagePublisher interface {
	Publish(context.Context, string, consumer.Message) (mqjetstream.PublishAck, error)
}

// Publisher maps outbox destinations to pre-provisioned JetStream subjects.
// It borrows the supplied client and does not manage stream creation.
type Publisher struct {
	client MessagePublisher
	routes map[string]string
}

func NewPublisher(client MessagePublisher, routes map[string]string) (*Publisher, error) {
	if client == nil || len(routes) == 0 || len(routes) > maximumRoutes {
		return nil, ErrInvalidRoutes
	}
	owned := make(map[string]string, len(routes))
	for destination, subject := range routes {
		if !validText(destination, maximumDestination) || !validSubject(subject) {
			return nil, ErrInvalidRoutes
		}
		owned[strings.Clone(destination)] = strings.Clone(subject)
	}
	return &Publisher{client: client, routes: owned}, nil
}

func (publisher *Publisher) Publish(ctx context.Context, message outbox.Message) (outbox.PublishAck, error) {
	if err := ctx.Err(); err != nil {
		return outbox.PublishAck{}, err
	}
	subject, exists := publisher.routes[message.Destination]
	if !exists {
		return outbox.PublishAck{}, &outbox.PublishError{Code: codeRouteNotConfigured, Retryable: false, Cause: ErrInvalidRoutes}
	}
	if err := validateMessage(message); err != nil {
		return outbox.PublishAck{}, permanent(codeInvalidMessage, err)
	}
	headers := make([]consumer.Header, 0, len(message.Metadata.Attributes)+2)
	if message.Metadata.CorrelationID != "" {
		headers = append(headers,
			consumer.Header{Key: logger.RequestIDHeader, Value: []byte(message.Metadata.CorrelationID)},
			consumer.Header{Key: correlationHeader, Value: []byte(message.Metadata.CorrelationID)},
		)
	}
	for _, attribute := range message.Metadata.Attributes {
		headers = append(headers, consumer.Header{Key: attribute.Key, Value: []byte(attribute.Value)})
	}
	ack, err := publisher.client.Publish(ctx, subject, consumer.Message{
		ID: message.ID, Topic: subject, Key: message.Key, Value: message.Payload, Headers: headers,
	})
	if err != nil {
		return outbox.PublishAck{}, &outbox.PublishError{
			Code: codePublish, Retryable: true, Ambiguous: true, Cause: err,
		}
	}
	return outbox.PublishAck{Reference: ack.Reference}, nil
}

func validateMessage(message outbox.Message) error {
	if !validText(message.ID, maximumMessageID) ||
		len(message.Metadata.Attributes) > maximumAttributes ||
		message.Metadata.CorrelationID != "" && logger.ValidateRequestID(message.Metadata.CorrelationID) != nil {
		return ErrInvalidMessage
	}
	for _, attribute := range message.Metadata.Attributes {
		if !validHeader(attribute.Key) || !validText(attribute.Value, maximumAttributeValue) && attribute.Value != "" {
			return ErrInvalidMessage
		}
		switch {
		case strings.EqualFold(attribute.Key, logger.RequestIDHeader),
			strings.EqualFold(attribute.Key, correlationHeader),
			strings.EqualFold(attribute.Key, "Nats-Msg-Id"),
			strings.EqualFold(attribute.Key, "Go-Common-Message-Key"):
			return ErrInvalidMessage
		}
	}
	return nil
}

func validText(value string, maximum int) bool {
	if value == "" || len(value) > maximum || strings.TrimSpace(value) != value || !utf8.ValidString(value) {
		return false
	}
	for _, character := range value {
		if unicode.IsControl(character) {
			return false
		}
	}
	return true
}

func validHeader(value string) bool {
	if value == "" || len(value) > maximumAttributeKey || strings.TrimSpace(value) != value {
		return false
	}
	for _, character := range value {
		if !(character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' ||
			character >= '0' && character <= '9' || character == '_' || character == '-' || character == '.') {
			return false
		}
	}
	return true
}

func validSubject(value string) bool {
	if !validText(value, maximumSubject) || strings.ContainsAny(value, "*>") {
		return false
	}
	for _, part := range strings.Split(value, ".") {
		if part == "" {
			return false
		}
	}
	return true
}

func permanent(code string, cause error) error {
	return &outbox.PublishError{Code: code, Retryable: false, Cause: cause}
}
