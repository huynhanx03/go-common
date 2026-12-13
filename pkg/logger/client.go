package logger

import (
	"context"
	"fmt"
	"os"
	"sync"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"github.com/huynhanx03/go-common/pkg/settings"
)

type Logger struct {
	base       *zap.Logger
	level      zap.AtomicLevel
	output     Output
	lifecycle  *loggerLifecycle
	callerSkip int
}

type loggerLifecycle struct {
	shutdownOnce sync.Once
	shutdown     func(context.Context) error
	shutdownErr  error
}

func (lifecycle *loggerLifecycle) shutdownWith(ctx context.Context) error {
	lifecycle.shutdownOnce.Do(func() {
		lifecycle.shutdownErr = lifecycle.shutdown(ctx)
	})
	return lifecycle.shutdownErr
}

func noopShutdown(context.Context) error { return nil }

func NewLogger(config settings.Logger) (*Logger, error) {
	config = withDefaults(config)
	environment := effectiveEnvironment(config)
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
	lifecycle := &loggerLifecycle{shutdown: noopShutdown}
	switch config.Output {
	case OutputStdout:
		cores := make([]zapcore.Core, 0, 2)
		if environment.IsDev() {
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
	if !environment.IsDev() && !config.DisableSampling {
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

func MustNewLogger(config settings.Logger) *Logger {
	log, err := NewLogger(config)
	if err != nil {
		panic(err)
	}
	return log
}

func Wrap(base *zap.Logger) *Logger {
	return &Logger{
		base:      base.WithOptions(zap.AddCallerSkip(1), zap.AddStacktrace(zapcore.ErrorLevel)),
		output:    OutputStdout,
		lifecycle: &loggerLifecycle{shutdown: noopShutdown},
	}
}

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
