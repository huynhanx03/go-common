package logger

import (
	"time"

	"github.com/huynhanx03/go-common/pkg/settings"
)

const (
	fieldTimestamp        = "timestamp"
	fieldLevel            = "severity"
	fieldService          = "service.name"
	fieldServiceNamespace = "service.namespace"
	fieldVersion          = "service.version"
	fieldEnvironment      = "deployment.environment.name"
	fieldProcessRole      = "process.role"
	fieldComponent        = "component"
	fieldLogger           = "logger"
	fieldMessage          = "message"
	fieldRequestID        = "request_id"
	fieldCorrelation      = "correlation_id"
	fieldTraceID          = "trace_id"
	fieldSpanID           = "span_id"
	fieldCodeFile         = "code_file"
	fieldCodeLine         = "code_line"
	fieldCodeFunction     = "code_function"
	fieldStacktrace       = "stacktrace"
	fieldDurationMS       = "duration_ms"
	fieldOTelContext      = "context"
	responseUnavailable   = "logger unavailable"

	defaultOTLPQueueSize       = 1024
	defaultOTLPBatchSize       = 256
	defaultOTLPExportInterval  = time.Second
	defaultOTLPExportTimeout   = 10 * time.Second
	defaultOTLPShutdownTimeout = 5 * time.Second
	maximumComponentNameBytes  = 128
	loggerInstrumentationScope = "github.com/huynhanx03/go-common/pkg/logger"

	defaultDevelopmentLevel   = "debug"
	defaultProductionLevel    = "info"
	defaultMaxSize            = 100
	defaultMaxBackups         = 5
	defaultMaxAge             = 30
	defaultSamplingInitial    = 100
	defaultSamplingThereafter = 100

	maxLoggerPathBytes       = 4096
	maxLoggerMetadataBytes   = 256
	maxLoggerVersionBytes    = 128
	maxRotationSizeMegabytes = 1 << 20
	maxRotationBackups       = 10_000
	maxRotationAgeDays       = 100 * 365
	maxSamplingEntries       = 10_000_000
	maxRequestIDBytes        = 128
	maxContextFields         = 16
	maxFieldKeyBytes         = 64
	maxFieldValueBytes       = 1024

	RequestIDHeader = "X-Request-ID"
)

type Output = settings.LoggerOutput

const (
	OutputStdout = settings.LoggerOutputStdout
	OutputOTLP   = settings.LoggerOutputOTLP
)
