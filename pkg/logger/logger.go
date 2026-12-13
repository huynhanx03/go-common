package logger

import (
	"context"
	"errors"
	"net/http"
	"syscall"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

func (log *Logger) Named(name string) *Logger {
	result := *log
	result.base = log.base.Named(name)
	return &result
}

func (log *Logger) With(fields ...zap.Field) *Logger {
	result := *log
	result.base = log.base.With(fields...)
	return &result
}

// DurationMS creates a numeric duration_ms field with fractional millisecond
// precision.
func DurationMS(duration time.Duration) zap.Field {
	return zap.Float64(fieldDurationMS, float64(duration)/float64(time.Millisecond))
}

func contextualFields(ctx context.Context, fields []zap.Field, includeTraceIdentity bool) []zap.Field {
	return append(contextLogFields(ctx, includeTraceIdentity), fields...)
}

func (log *Logger) Debug(ctx context.Context, message string, fields ...zap.Field) {
	log.write(ctx, zap.DebugLevel, message, fields...)
}
func (log *Logger) Info(ctx context.Context, message string, fields ...zap.Field) {
	log.write(ctx, zap.InfoLevel, message, fields...)
}
func (log *Logger) Warn(ctx context.Context, message string, fields ...zap.Field) {
	log.write(ctx, zap.WarnLevel, message, fields...)
}
func (log *Logger) Error(ctx context.Context, message string, fields ...zap.Field) {
	log.write(ctx, zap.ErrorLevel, message, fields...)
}
func (log *Logger) DPanic(ctx context.Context, message string, fields ...zap.Field) {
	log.write(ctx, zap.DPanicLevel, message, fields...)
}
func (log *Logger) Panic(ctx context.Context, message string, fields ...zap.Field) {
	log.write(ctx, zap.PanicLevel, message, fields...)
}
func (log *Logger) Fatal(ctx context.Context, message string, fields ...zap.Field) {
	log.write(ctx, zap.FatalLevel, message, fields...)
}

func (log *Logger) write(ctx context.Context, level zapcore.Level, message string, fields ...zap.Field) {
	entry := log.base.Check(level, message)
	if entry == nil {
		return
	}
	contextFields := contextualFields(ctx, fields, log.output == OutputStdout)
	contextFields = append(contextFields, callerFields(log.callerSkip)...)
	if log.output == OutputOTLP {
		contextFields = append(contextFields, zap.Any(fieldOTelContext, ctx))
	}
	entry.Write(contextFields...)
}

// Core returns the Zap core with source fields for compatibility integrations.
func (log *Logger) Core() zapcore.Core {
	core := log.base.Core()
	if _, wrapped := core.(sourceCore); wrapped {
		return core
	}
	return sourceCore{Core: core}
}

// Enabled reports whether the current core accepts the given level.
func (log *Logger) Enabled(level zapcore.Level) bool { return log.base.Core().Enabled(level) }

// Shutdown flushes buffered log records and releases any exporter owned by the logger.
// ctx must be non-nil.
func (log *Logger) Shutdown(ctx context.Context) error {
	if log == nil || log.base == nil {
		return ErrInvalidLogger
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultOTLPShutdownTimeout)
		defer cancel()
	}
	err := log.base.Sync()
	if err != nil && isStdoutSyncErr(err) {
		err = nil
	}
	return errors.Join(err, log.lifecycle.shutdownWith(ctx))
}

func isStdoutSyncErr(err error) bool {
	return errors.Is(err, syscall.ENOTTY) || errors.Is(err, syscall.EINVAL) ||
		errors.Is(err, syscall.EBADF) || errors.Is(err, syscall.ENOTSUP)
}

func (log *Logger) SetLevel(level string) (resultErr error) {
	if log == nil || log.base == nil {
		return ErrInvalidLogger
	}
	defer func() {
		if recover() != nil {
			resultErr = ErrInvalidLogger
		}
	}()
	var parsed zapcore.Level
	if err := parsed.UnmarshalText([]byte(level)); err != nil {
		return err
	}
	log.level.SetLevel(parsed)
	return nil
}

func (log *Logger) Level() zapcore.Level {
	level, valid := log.currentLevel()
	if !valid {
		return zapcore.InfoLevel
	}
	return level
}

func (log *Logger) CurrentLevel() string {
	level, valid := log.currentLevel()
	if !valid {
		return ""
	}
	return level.String()
}

// LevelHandler exposes Zap's level handler. Mount only on a protected endpoint.
// Deprecated: prefer an authenticated, authorized, audited, time-bounded control surface.
func (log *Logger) LevelHandler() http.Handler {
	if _, valid := log.currentLevel(); !valid {
		return http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
			http.Error(writer, responseUnavailable, http.StatusServiceUnavailable)
		})
	}
	return log.level
}

func (log *Logger) currentLevel() (level zapcore.Level, valid bool) {
	if log == nil || log.base == nil {
		return zapcore.InfoLevel, false
	}
	defer func() {
		if recover() != nil {
			level, valid = zapcore.InfoLevel, false
		}
	}()
	return log.level.Level(), true
}
