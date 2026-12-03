package mcpserver

import (
	"context"
	"log/slog"
)

// The SDK reports every connect and disconnect at info level, which in stateless mode is three lines per request.
// It gets the injected logger behind a filter that lets only warnings and errors through.

// sdkLogger returns logger restricted to warnings and errors
func sdkLogger(logger *slog.Logger) *slog.Logger {
	return slog.New(warningsOnly{logger.Handler()})
}

type warningsOnly struct {
	slog.Handler
}

func (h warningsOnly) Enabled(ctx context.Context, level slog.Level) bool {
	return level >= slog.LevelWarn && h.Handler.Enabled(ctx, level)
}

func (h warningsOnly) WithAttrs(attrs []slog.Attr) slog.Handler {
	return warningsOnly{h.Handler.WithAttrs(attrs)}
}

func (h warningsOnly) WithGroup(name string) slog.Handler {
	return warningsOnly{h.Handler.WithGroup(name)}
}
