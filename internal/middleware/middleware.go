// Package middleware applies request identity, recovery, and access logging.
package middleware

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"github.com/zaheercena/surgefront/internal/httpx"
	"github.com/zaheercena/surgefront/internal/logging"
	"github.com/zaheercena/surgefront/internal/observability"
)

// Wrap installs the standard middleware around next.
// The outermost middleware assigns the request ID so every later log can use it.
func Wrap(logger *slog.Logger, next http.Handler) http.Handler {
	return requestID(trace(accessLog(logger, securityHeaders(recoverer(logger, next)))))
}

func trace(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		traceID, spanID, parentID := observability.Begin(r.Header.Get("traceparent"))
		if header := observability.Traceparent(traceID, spanID); header != "" {
			w.Header().Set("traceparent", header)
		}
		ctx := logging.WithTrace(r.Context(), traceID, spanID)
		ctx = observability.WithSpan(ctx, observability.Span{
			TraceID: traceID, SpanID: spanID, ParentID: parentID, Start: time.Now(), Name: "http",
		})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func requestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-ID")
		if !validRequestID(id) {
			id = newRequestID()
		}
		w.Header().Set("X-Request-ID", id)
		ctx := logging.WithRequestID(r.Context(), id)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func accessLog(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		start := time.Now()
		next.ServeHTTP(sw, r)
		route := logPath(r.URL.Path)
		if state, ok := observability.SpanFrom(r.Context()); ok {
			state.End = time.Now()
			state.Status = sw.status
			state.Method = r.Method
			state.Route = route
			observability.Export(state)
		}
		if logger == nil {
			return
		}
		level := accessLevel(r.URL.Path, sw.status)
		logger.Log(r.Context(), level, "request",
			"method", r.Method,
			"path", route,
			"status", sw.status,
			"duration_ms", time.Since(start).Milliseconds(),
			"bytes", sw.bytes,
			"remote_addr", r.RemoteAddr,
		)
	})
}

func logPath(path string) string {
	const prefix = "/api/v1/queue/status/"
	if strings.HasPrefix(path, prefix) && len(path) > len(prefix) {
		return prefix + ":id"
	}
	return path
}

func accessLevel(path string, status int) slog.Level {
	probe := path == "/api/v1/health" || path == "/api/v1/ready" || path == "/api/v1/metrics"
	switch {
	case status >= 500 && probe:
		return slog.LevelWarn
	case status >= 500:
		return slog.LevelError
	case status >= 400:
		return slog.LevelWarn
	case probe:
		return slog.LevelDebug
	default:
		return slog.LevelInfo
	}
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

func recoverer(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			recovered := recover()
			if recovered == nil {
				return
			}
			if logger != nil {
				logger.ErrorContext(r.Context(), "panic recovered",
					"panic", fmt.Sprint(recovered),
					"stack", string(debug.Stack()),
				)
			}
			if !alreadyWritten(w) {
				httpx.WriteError(w, http.StatusInternalServerError, "internal_error", "internal server error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func alreadyWritten(w http.ResponseWriter) bool {
	for {
		if sw, ok := w.(*statusWriter); ok {
			return sw.wroteHeader
		}
		unwrap, ok := w.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			return false
		}
		w = unwrap.Unwrap()
	}
}

type statusWriter struct {
	http.ResponseWriter
	status      int
	bytes       int
	wroteHeader bool
}

func (w *statusWriter) WriteHeader(status int) {
	if w.wroteHeader {
		return
	}
	w.wroteHeader = true
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	n, err := w.ResponseWriter.Write(p)
	w.bytes += n
	return n, err
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func validRequestID(id string) bool {
	if len(id) < 8 || len(id) > 128 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '.', c == '_', c == '-':
		default:
			return false
		}
	}
	return true
}

func newRequestID() string {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return hex.EncodeToString([]byte(time.Now().UTC().Format(time.RFC3339Nano)))
	}
	return hex.EncodeToString(buf[:])
}
