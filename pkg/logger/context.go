package logger

import (
	"context"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/zap"

	commonbytes "github.com/huynhanx03/go-common/pkg/bytes"
)

type fieldsContextKey struct{}
type componentContextKey struct{}


type Field struct {
	Key   string
	Value string
}

var reservedFieldKeys = map[string]struct{}{
	fieldTimestamp:        {},
	fieldLevel:            {},
	fieldService:          {},
	fieldServiceNamespace: {},
	fieldVersion:          {},
	fieldEnvironment:      {},
	fieldProcessRole:      {},
	fieldComponent:        {},
	fieldLogger:           {},
	fieldMessage:          {},
	fieldOTelContext:      {},
	fieldRequestID:        {},
	fieldCorrelation:      {},
	fieldTraceID:          {},
	fieldSpanID:           {},
	fieldCodeFile:         {},
	fieldCodeLine:         {},
	fieldCodeFunction:     {},
	fieldStacktrace:       {},
}

func String(key, value string) Field {
	return Field{Key: key, Value: value}
}

func InheritContext(destination, source context.Context) context.Context {
	fields, _ := source.Value(fieldsContextKey{}).([]Field)
	if len(fields) > 0 {
		destination = WithFields(destination, fields...)
	}
	if component, _ := source.Value(componentContextKey{}).(string); component != "" {
		destination = WithComponent(destination, component)
	}
	return destination
}

func WithComponent(ctx context.Context, component string) context.Context {
	if !validComponent(component) {
		return ctx
	}
	span := trace.SpanFromContext(ctx)
	if span.IsRecording() {
		span.SetAttributes(attribute.String(fieldComponent, component))
	}
	return context.WithValue(ctx, componentContextKey{}, component)
}

func WithFields(ctx context.Context, fields ...Field) context.Context {
	existing, _ := ctx.Value(fieldsContextKey{}).([]Field)
	accepted := make([]Field, 0, min(maxContextFields, len(existing)+len(fields)))
	seen := make(map[string]struct{}, maxContextFields)
	appendValid := func(field Field) {
		if len(accepted) >= maxContextFields || !validField(field) {
			return
		}
		normalized := strings.ToLower(field.Key)
		if _, exists := seen[normalized]; exists {
			return
		}
		seen[normalized] = struct{}{}
		accepted = append(accepted, field)
	}
	for _, field := range existing {
		appendValid(field)
	}
	for _, field := range fields {
		appendValid(field)
	}
	if len(accepted) == 0 {
		return ctx
	}
	return context.WithValue(ctx, fieldsContextKey{}, accepted)
}

func contextLogFields(ctx context.Context, includeTraceIdentity bool) []zap.Field {
	fields, _ := ctx.Value(fieldsContextKey{}).([]Field)
	zapFields := make([]zap.Field, 0, len(fields)+4)
	if component, _ := ctx.Value(componentContextKey{}).(string); component != "" {
		zapFields = append(zapFields, zap.String(fieldComponent, component))
	}
	if id := RequestID(ctx); id != "" {
		zapFields = append(zapFields, zap.String(fieldRequestID, id))
	}
	if id := CorrelationID(ctx); id != "" {
		zapFields = append(zapFields, zap.String(fieldCorrelation, id))
	}
	if span := trace.SpanContextFromContext(ctx); includeTraceIdentity && span.IsValid() {
		zapFields = append(zapFields,
			zap.String(fieldTraceID, span.TraceID().String()),
			zap.String(fieldSpanID, span.SpanID().String()),
		)
	}
	for _, field := range fields {
		if validField(field) {
			zapFields = append(zapFields, zap.String(field.Key, field.Value))
		}
	}
	return zapFields
}

func validComponent(component string) bool {
	if !validLoggerText(component, maximumComponentNameBytes, false) {
		return false
	}
	for index := range len(component) {
		if !commonbytes.IsASCIINameByte(component[index]) {
			return false
		}
	}
	return true
}

func validField(field Field) bool {
	if len(field.Key) == 0 || len(field.Key) > maxFieldKeyBytes {
		return false
	}
	normalized := strings.ToLower(field.Key)
	if _, reserved := reservedFieldKeys[normalized]; reserved {
		return false
	}
	for index := 0; index < len(field.Key); index++ {
		if !commonbytes.IsASCIINameByte(field.Key[index]) {
			return false
		}
	}
	if len(field.Value) > maxFieldValueBytes || !utf8.ValidString(field.Value) {
		return false
	}
	for _, char := range field.Value {
		if unicode.IsControl(char) {
			return false
		}
	}
	return true
}
