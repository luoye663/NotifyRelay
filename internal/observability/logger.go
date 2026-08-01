// Package observability configures application logging.
package observability

import (
	"io"
	"log/slog"

	"github.com/yourname/notifyrelay/internal/buildinfo"
)

func NewLogger(output io.Writer, level string) *slog.Logger {
	var slogLevel slog.Level
	switch level {
	case "debug":
		slogLevel = slog.LevelDebug
	case "warn":
		slogLevel = slog.LevelWarn
	case "error":
		slogLevel = slog.LevelError
	default:
		slogLevel = slog.LevelInfo
	}
	info := buildinfo.Current()
	handler := slog.NewJSONHandler(output, &slog.HandlerOptions{Level: slogLevel})
	return slog.New(redactingHandler{Handler: handler}).With(
		"service", "notifyrelay",
		"version", info.Version,
	)
}
