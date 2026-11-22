package logger

import (
	"runtime"
	"runtime/debug"
	"strings"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

func callerFields(skip int) []zap.Field {
	var pcs [32]uintptr
	n := runtime.Callers(2, pcs[:])
	frames := runtime.CallersFrames(pcs[:n])
	for {
		frame, more := frames.Next()
		if !isInfrastructureFrame(frame.Function) {
			if skip > 0 {
				skip--
			} else if frame.File != "" && frame.Line > 0 {
				return []zap.Field{
					zap.String(fieldCodeFile, frame.File),
					zap.Int(fieldCodeLine, frame.Line),
					zap.String(fieldCodeFunction, frame.Function),
				}
			}
		}
		if !more {
			return nil
		}
	}
}

// isInfrastructureFrame skips wrappers and generated database code while
// resolving a call site; it never filters or suppresses the log entry.
func isInfrastructureFrame(function string) bool {
	return strings.HasPrefix(function, "runtime.") ||
		strings.Contains(function, "/pkg/logger.") ||
		strings.Contains(function, "/pkg/database/ent.") ||
		strings.Contains(function, "database/sql.") ||
		strings.Contains(function, "go.uber.org/zap") ||
		strings.Contains(function, "entgo.io/ent/") ||
		strings.Contains(function, "/ent.") ||
		strings.Contains(function, "/ent/") ||
		strings.Contains(function, "/ent/generate.") ||
		strings.Contains(function, "/internal/ent.") ||
		strings.Contains(function, "/internal/ent/") ||
		strings.Contains(function, "github.com/lib/pq.") ||
		strings.Contains(function, "github.com/jackc/pgx")
}

type sourceCore struct {
	zapcore.Core
}

func (core sourceCore) With(fields []zapcore.Field) zapcore.Core {
	return sourceCore{Core: core.Core.With(fields)}
}

func (core sourceCore) Check(entry zapcore.Entry, checked *zapcore.CheckedEntry) *zapcore.CheckedEntry {
	if !core.Enabled(entry.Level) {
		return checked
	}
	return checked.AddCore(entry, core)
}

func (core sourceCore) Write(entry zapcore.Entry, fields []zapcore.Field) error {
	if entry.Level >= zapcore.ErrorLevel && entry.Stack == "" && !hasField(fields, fieldStacktrace) {
		fields = append(fields, zap.String(fieldStacktrace, string(debug.Stack())))
	}
	if hasSourceFields(fields) {
		return core.Core.Write(entry, fields)
	}
	return core.Core.Write(entry, append(fields, callerFields(0)...))
}

func hasField(fields []zapcore.Field, key string) bool {
	for _, field := range fields {
		if field.Key == key {
			return true
		}
	}
	return false
}

func hasSourceFields(fields []zapcore.Field) bool {
	var foundFile, foundLine, foundFunction bool
	for _, field := range fields {
		switch field.Key {
		case fieldCodeFile:
			foundFile = true
		case fieldCodeLine:
			foundLine = true
		case fieldCodeFunction:
			foundFunction = true
		}
	}
	return foundFile && foundLine && foundFunction
}
