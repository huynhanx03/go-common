package logger

import (
	"fmt"
	"os"
	"sync"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"github.com/huynhanx03/go-common/pkg/settings"
)

// Logger writes structured entries enriched with request, trace, and source identity.
type Logger struct {
	base       *zap.Logger
	level      zap.AtomicLevel
	output     Output
	lifecycle  *loggerLifecycle
	callerSkip int
}

// Output selects the logger's single output path.
type Output string

const (
	OutputStdout Output = defaultOutput
	OutputOTLP   Output = "otlp"
)

type loggerLifecycle struct {
	once     sync.Once
	shutdown func() error
	err      error
}

func (lifecycle *loggerLifecycle) close() error {
	if lifecycle == nil {
		return nil
	}
	lifecycle.once.Do(func() {
		lifecycle.err = lifecycle.shutdown()
	})
	return lifecycle.err
}

// LoggerConfig controls output, service metadata, rotation, sampling, and level.
type LoggerConfig struct {
	// Mode selects readable console output in dev and JSON output otherwise.
	Mode settings.Env
	// Level is the minimum level; it defaults to debug in dev and info otherwise.
	Level string
	// Service metadata identifies this process in logs and telemetry.
	Service          string
	ServiceNamespace string
	ProcessRole      string
	Env              settings.Env
	Version          string

	// Output chooses stdout or OTLP. OTLP is asynchronous and uses a bounded
	// queue; it does not fall back to stdout or a file when export fails.
	Output       Output
	OTLPEndpoint string

	// Filename enables an additional rotating JSON file output.
	Filename   string
	MaxSize    int // megabytes
	MaxBackups int
	MaxAge     int // days
	Compress   bool

	// Sampling limits repeated messages outside dev mode.
	SamplingInitial    int
	SamplingThereafter int
	DisableSampling    bool
}

// NewLogger validates configuration and creates the configured structured
// logger. OTLP output is the only sink when selected.
func NewLogger(config LoggerConfig) (*Logger, error) {
	config = config.withDefaults()
	if err := validateConfig(config); err != nil {
		return nil, err
	}
	level, err := parseLevel(config.Level)
	if err != nil {
		return nil, fmt.Errorf("%w: level: %v", ErrInvalidConfig, err)
	}
	if config.Output == OutputStdout && config.Filename != "" {
		if err := prepareLogFile(config.Filename); err != nil {
			return nil, err
		}
	}

	atomicLevel := zap.NewAtomicLevelAt(level)
	var core zapcore.Core
	var lifecycle *loggerLifecycle
	switch config.Output {
	case OutputStdout:
		cores := make([]zapcore.Core, 0, 2)
		if config.Mode.IsDev() {
			cores = append(cores, zapcore.NewCore(
				zapcore.NewConsoleEncoder(consoleEncoderConfig()), zapcore.AddSync(os.Stdout), atomicLevel,
			))
		} else {
			cores = append(cores, zapcore.NewCore(
				zapcore.NewJSONEncoder(fileEncoderConfig()), zapcore.AddSync(os.Stdout), atomicLevel,
			))
		}
		if config.Filename != "" {
			cores = append(cores, zapcore.NewCore(
				zapcore.NewJSONEncoder(fileEncoderConfig()), zapcore.AddSync(newRotator(config)), atomicLevel,
			))
		}
		core = zapcore.NewTee(cores...)
	case OutputOTLP:
		otlpCore, shutdown, coreErr := newOTLPCore(config)
		if coreErr != nil {
			return nil, coreErr
		}
		core = levelCore{Core: otlpCore, level: atomicLevel}
		lifecycle = &loggerLifecycle{shutdown: shutdown}
	default:
		return nil, ErrInvalidConfig
	}
	if !config.Mode.IsDev() && !config.DisableSampling {
		core = zapcore.NewSamplerWithOptions(core, time.Second, config.SamplingInitial, config.SamplingThereafter)
	}
	if config.Output == OutputStdout {
		if fields := serviceFields(config); len(fields) > 0 {
			core = core.With(fields)
		}
	}
	options := []zap.Option{zap.AddStacktrace(zapcore.ErrorLevel)}
	return &Logger{base: zap.New(core, options...), level: atomicLevel, output: config.Output, lifecycle: lifecycle}, nil
}

// MustNewLogger creates a logger or panics when configuration is invalid.
// Deprecated: call NewLogger and handle its error.
func MustNewLogger(config LoggerConfig) *Logger {
	log, err := NewLogger(config)
	if err != nil {
		panic(err)
	}
	return log
}

// Wrap adapts an injected Zap logger to the context-aware logger API.
func Wrap(base *zap.Logger) *Logger {
	return &Logger{
		base:   base.WithOptions(zap.AddCallerSkip(1), zap.AddStacktrace(zapcore.ErrorLevel)),
		output: OutputStdout,
	}
}

// WithCallerSkip returns a logger that skips additional wrapper frames when
// recording code location fields.
func (log *Logger) WithCallerSkip(skip int) *Logger {
	if skip <= 0 {
		return log
	}
	result := *log
	result.callerSkip += skip
	return &result
}

type levelCore struct {
	zapcore.Core
	level zapcore.LevelEnabler
}

func (core levelCore) Enabled(level zapcore.Level) bool {
	return core.level.Enabled(level) && core.Core.Enabled(level)
}

func (core levelCore) Check(entry zapcore.Entry, checked *zapcore.CheckedEntry) *zapcore.CheckedEntry {
	if !core.Enabled(entry.Level) {
		return checked
	}
	return core.Core.Check(entry, checked)
}

func (core levelCore) With(fields []zapcore.Field) zapcore.Core {
	return levelCore{Core: core.Core.With(fields), level: core.level}
}
