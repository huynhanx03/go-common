package logger

import (
	"context"
	"fmt"

	commonbytes "github.com/huynhanx03/go-common/pkg/bytes"
)

type requestIDContextKey struct{}
type correlationIDContextKey struct{}

// WithRequestID stores a validated request ID in ctx. Invalid values are ignored;
// ctx must be non-nil.
func WithRequestID(ctx context.Context, id string) context.Context {
	if ValidateRequestID(id) != nil {
		return ctx
	}
	ctx = context.WithValue(ctx, requestIDContextKey{}, id)
	return WithCorrelationID(ctx, id)
}

// RequestID returns the request ID carried by ctx, or an empty string. ctx must
// be non-nil.
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDContextKey{}).(string)
	if ValidateRequestID(id) != nil {
		return ""
	}
	return id
}

// WithCorrelationID stores an internal correlation ID in ctx. For requests
// entering through Envoy, use the same value as RequestID. ctx must be non-nil.
func WithCorrelationID(ctx context.Context, id string) context.Context {
	if ValidateRequestID(id) != nil {
		return ctx
	}
	return context.WithValue(ctx, correlationIDContextKey{}, id)
}

// CorrelationID returns the internal correlation ID carried by ctx, or empty.
// ctx must be non-nil.
func CorrelationID(ctx context.Context) string {
	id, _ := ctx.Value(correlationIDContextKey{}).(string)
	if ValidateRequestID(id) != nil {
		return ""
	}
	return id
}

func ValidateRequestID(id string) error {
	if len(id) == 0 {
		return fmt.Errorf("%w: empty", ErrInvalidRequestID)
	}
	if len(id) > maxRequestIDBytes {
		return fmt.Errorf("%w: exceeds %d bytes", ErrInvalidRequestID, maxRequestIDBytes)
	}
	for index := 0; index < len(id); index++ {
		if !commonbytes.IsASCIIIdentifierByte(id[index]) {
			return fmt.Errorf("%w: unsupported character at byte %d", ErrInvalidRequestID, index)
		}
	}
	return nil
}
