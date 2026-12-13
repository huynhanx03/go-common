package jetstream

import (
	"context"
	"encoding/base64"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/huynhanx03/go-common/pkg/mq/consumer"
	"github.com/nats-io/nats.go"
	jsapi "github.com/nats-io/nats.go/jetstream"
)

const messageKeyHeader = "Go-Common-Message-Key"

type messagePublisher interface {
	PublishMsg(context.Context, *nats.Msg, ...jsapi.PublishOpt) (*jsapi.PubAck, error)
}

type publisher struct{ client messagePublisher }

// Publish synchronously publishes a message and returns only after JetStream
// confirms storage. A stable ID enables JetStream's bounded duplicate window.
func (client *Client) Publish(ctx context.Context, subject string, message consumer.Message) (PublishAck, error) {
	if client.closed.Load() {
		return PublishAck{}, ErrClientClosed
	}
	return (&publisher{client: client.api}).Publish(ctx, subject, message)
}

func (publisher *publisher) Publish(ctx context.Context, subject string, message consumer.Message) (PublishAck, error) {
	if ctx == nil || !validSubject(subject) || message.Topic != "" && message.Topic != subject {
		return PublishAck{}, ErrInvalidMessage
	}
	if message.ID != "" && !consumer.IsValidMessageID(message.ID) {
		return PublishAck{}, ErrInvalidMessage
	}
	if len(message.Headers) > maximumHeaders || len(message.Key) > maximumMessageKey {
		return PublishAck{}, ErrInvalidMessage
	}
	request := &nats.Msg{Subject: subject, Data: message.Value, Header: make(nats.Header)}
	headerBytes := 0
	for _, header := range message.Headers {
		if !validHeader(header.Key) || strings.EqualFold(header.Key, jsapi.MsgIDHeader) || strings.EqualFold(header.Key, messageKeyHeader) {
			return PublishAck{}, ErrInvalidMessage
		}
		if !validHeaderValue(header.Value) {
			return PublishAck{}, ErrInvalidMessage
		}
		headerBytes += len(header.Key) + len(header.Value)
		if headerBytes > maximumHeadersBytes {
			return PublishAck{}, ErrInvalidMessage
		}
		request.Header.Add(header.Key, string(header.Value))
	}
	if len(message.Key) > 0 {
		request.Header.Set(messageKeyHeader, base64.RawURLEncoding.EncodeToString(message.Key))
	}
	options := make([]jsapi.PublishOpt, 0, 1)
	if message.ID != "" {
		request.Header.Set(jsapi.MsgIDHeader, message.ID)
		options = append(options, jsapi.WithMsgID(message.ID))
	}
	ack, err := publisher.client.PublishMsg(ctx, request, options...)
	if err != nil {
		return PublishAck{}, err
	}
	if ack == nil {
		return PublishAck{}, ErrMissingAcknowledgement
	}
	return PublishAck{Reference: ack.Stream + ":" + strconv.FormatUint(ack.Sequence, 10)}, nil
}

func validSubject(value string) bool {
	if value == "" || len(value) > maximumSubjectLength || strings.TrimSpace(value) != value || strings.ContainsAny(value, "*>") {
		return false
	}
	for _, token := range strings.Split(value, ".") {
		if token == "" || strings.ContainsAny(token, " \t\r\n") {
			return false
		}
	}
	return true
}

func validHeader(value string) bool {
	if value == "" || strings.TrimSpace(value) != value {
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

func validHeaderValue(value []byte) bool {
	if len(value) > maximumHeaderValue || !utf8.Valid(value) {
		return false
	}
	for _, character := range string(value) {
		if unicode.IsControl(character) {
			return false
		}
	}
	return true
}

type PublishAck struct{ Reference string }
