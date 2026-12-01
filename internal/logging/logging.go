// Package logging configures structured logs and redacts credentials.
package logging

import (
	"context"
	"io"
	"log/slog"
	"os"
	"regexp"
)

type contextKey struct{}

type traceKey struct{}

type traceIDs struct {
	trace string
	span  string
}

// WithRequestID returns a context that carries a request identifier.
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, contextKey{}, id)
}

// RequestID returns the request identifier stored in ctx.
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(contextKey{}).(string)
	return id
}

// WithTrace returns a context that carries W3C trace and span ids.
func WithTrace(ctx context.Context, traceID, spanID string) context.Context {
	return context.WithValue(ctx, traceKey{}, traceIDs{trace: traceID, span: spanID})
}

// Trace returns the trace and span ids stored in ctx.
func Trace(ctx context.Context) (traceID, spanID string) {
	ids, _ := ctx.Value(traceKey{}).(traceIDs)
	return ids.trace, ids.span
}

// New returns a logger that writes text or JSON to out.
// A nil writer uses stderr. Unknown formats use JSON.
func New(out io.Writer, level slog.Level, format string) *slog.Logger {
	if out == nil {
		out = os.Stderr
	}
	opts := &slog.HandlerOptions{Level: level}
	if level <= slog.LevelDebug {
		opts.AddSource = true
	}
	var base slog.Handler
	switch format {
	case "text":
		base = slog.NewTextHandler(out, opts)
	default:
		base = slog.NewJSONHandler(out, opts)
	}
	return slog.New(&contextHandler{next: base})
}

type contextHandler struct {
	next slog.Handler
}

func (h *contextHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

func (h *contextHandler) Handle(ctx context.Context, record slog.Record) error {
	if id := RequestID(ctx); id != "" {
		record.AddAttrs(slog.String("request_id", id))
	}
	if traceID, spanID := Trace(ctx); traceID != "" {
		record.AddAttrs(slog.String("trace_id", traceID), slog.String("span_id", spanID))
	}
	return h.next.Handle(ctx, record)
}

func (h *contextHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &contextHandler{next: h.next.WithAttrs(attrs)}
}

func (h *contextHandler) WithGroup(name string) slog.Handler {
	return &contextHandler{next: h.next.WithGroup(name)}
}

var (
	userinfo    = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://)([^/\s@]+)@`)
	querySecret = regexp.MustCompile(`(?i)([?&](?:password|passwd|secret|token|api_key)=)[^&\s]+`)
)

// Redact hides URL userinfo and common secret query parameters.
func Redact(s string) string {
	s = userinfo.ReplaceAllString(s, "${1}REDACTED@")
	return querySecret.ReplaceAllString(s, "${1}REDACTED")
}
