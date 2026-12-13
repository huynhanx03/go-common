package logger

import (
	"context"
	"fmt"
	"strings"

	"go.opentelemetry.io/contrib/bridges/otelzap"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	"go.opentelemetry.io/otel/sdk/resource"
	"go.uber.org/zap/zapcore"

	"github.com/huynhanx03/go-common/pkg/settings"
)

func newOTLPCore(config settings.Logger) (zapcore.Core, func(context.Context) error, error) {
	ctx := context.Background()
	endpoint := strings.TrimRight(config.OTLPEndpoint, "/")
	if !strings.HasSuffix(endpoint, "/v1/logs") {
		endpoint += "/v1/logs"
	}
	exporter, err := otlploghttp.New(ctx, otlploghttp.WithEndpointURL(endpoint))
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %w", ErrOTLPExporter, err)
	}
	res := resource.NewSchemaless(resourceAttributes(config)...)
	provider := sdklog.NewLoggerProvider(
		sdklog.WithResource(res),
		sdklog.WithProcessor(sdklog.NewBatchProcessor(
			exporter,
			sdklog.WithMaxQueueSize(defaultOTLPQueueSize),
			sdklog.WithExportMaxBatchSize(defaultOTLPBatchSize),
			sdklog.WithExportInterval(defaultOTLPExportInterval),
			sdklog.WithExportTimeout(defaultOTLPExportTimeout),
		)),
	)
	core := otelzap.NewCore(loggerInstrumentationScope, otelzap.WithLoggerProvider(provider))
	return core, provider.Shutdown, nil
}

func resourceAttributes(config settings.Logger) []attribute.KeyValue {
	attributes := make([]attribute.KeyValue, 0, 5)
	if config.Service != "" {
		attributes = append(attributes, attribute.String(fieldService, config.Service))
	}
	if config.ServiceNamespace != "" {
		attributes = append(attributes, attribute.String(fieldServiceNamespace, config.ServiceNamespace))
	}
	if config.Version != "" {
		attributes = append(attributes, attribute.String(fieldVersion, config.Version))
	}
	if config.Environment != "" {
		attributes = append(attributes, attribute.String(fieldEnvironment, string(config.Environment)))
	}
	if config.ProcessRole != "" {
		attributes = append(attributes, attribute.String(fieldProcessRole, config.ProcessRole))
	}
	return attributes
}
