// Package zlog is a thin wrapper around zerolog used by the lazel-agents
// runtime and user tools.
package zlog

import (
	"context"
	"io"
	"os"
	"time"

	"github.com/rs/zerolog"
)

// OutputStyle selects the log output format.
type OutputStyle string

const (
	// ConsoleOutputStyle is a human-readable format for local development.
	ConsoleOutputStyle = OutputStyle("console")
	// JSONOutputStyle is a machine-readable format for production.
	JSONOutputStyle = OutputStyle("json")
)

// Logger is the zerolog logger type exposed to tools.
type Logger = zerolog.Logger

// Level is the zerolog level type.
type Level = zerolog.Level

const (
	DebugLevel = zerolog.DebugLevel
	InfoLevel  = zerolog.InfoLevel
	WarnLevel  = zerolog.WarnLevel
	ErrorLevel = zerolog.ErrorLevel
)

// Config describes logging settings; it is embedded into the agent config.
type Config struct {
	Level       string      `mapstructure:"level"`
	OutputStyle OutputStyle `mapstructure:"outputStyle"`
}

// New creates a logger writing to w (os.Stdout when w is nil) with a fixed
// service_name field.
func New(serviceName string, level zerolog.Level, style OutputStyle, w io.Writer) *Logger {
	if w == nil {
		w = os.Stdout
	}

	var out io.Writer = w
	switch style {
	case ConsoleOutputStyle:
		out = zerolog.NewConsoleWriter(func(cw *zerolog.ConsoleWriter) {
			cw.Out = w
			cw.TimeFormat = time.RFC3339Nano
		})
	case JSONOutputStyle:
	default:
		style = JSONOutputStyle
	}

	l := zerolog.New(out).
		Level(level).
		With().
		Str("service_name", serviceName).
		Timestamp().
		Logger()
	return &l
}

// Nop returns a disabled logger.
func Nop() *Logger {
	l := zerolog.Nop()
	return &l
}

// ParseLevel parses a zerolog level string.
func ParseLevel(level string) (zerolog.Level, error) {
	return zerolog.ParseLevel(level)
}

// WithContext stores the logger in ctx so it can be retrieved with FromContext.
func WithContext(ctx context.Context, l *Logger) context.Context {
	return l.WithContext(ctx)
}

// FromContext returns the logger stored in ctx, or a disabled logger.
func FromContext(ctx context.Context) *Logger {
	if ctx == nil {
		nop := zerolog.Nop()
		return &nop
	}
	return zerolog.Ctx(ctx)
}
