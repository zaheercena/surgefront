package middleware_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zaheercena/surgefront/internal/logging"
	"github.com/zaheercena/surgefront/internal/middleware"
)

func TestRequestIDAndSecurityHeaders(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo}))
	handler := middleware.Wrap(logger, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/other", nil)
	req.Header.Set("X-Request-ID", "bad id\r\nX-Injected")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d", rec.Code)
	}
	got := rec.Header().Get("X-Request-ID")
	if got == "" || strings.Contains(got, " ") || strings.Contains(got, "\n") || got == "bad id\r\nX-Injected" {
		t.Fatalf("request id = %q", got)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("headers = %#v", rec.Header())
	}
	if !strings.Contains(buf.String(), "/api/v1/other") {
		t.Fatalf("access log = %s", buf.String())
	}
}

func TestSessionPathIsRedactedAndTraced(t *testing.T) {
	var buf bytes.Buffer
	logger := logging.New(&buf, slog.LevelInfo, "json")
	handler := middleware.Wrap(logger, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	req := httptest.NewRequest(http.MethodGet, "/api/v1/queue/status/session-secret-value", nil)
	req.Header.Set("traceparent", "00-0123456789abcdef0123456789abcdef-0123456789abcdef-01")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if strings.Contains(buf.String(), "session-secret-value") {
		t.Fatalf("session id logged: %s", buf.String())
	}
	if !strings.Contains(buf.String(), "/api/v1/queue/status/:id") || !strings.Contains(buf.String(), "0123456789abcdef0123456789abcdef") {
		t.Fatalf("access log = %s", buf.String())
	}
	if !strings.HasPrefix(rec.Header().Get("traceparent"), "00-0123456789abcdef0123456789abcdef-") {
		t.Fatalf("traceparent = %s", rec.Header().Get("traceparent"))
	}
}

func TestInboundRequestIDIsPreserved(t *testing.T) {
	handler := middleware.Wrap(slog.New(slog.DiscardHandler), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	req := httptest.NewRequest(http.MethodGet, "/v", nil)
	req.Header.Set("X-Request-ID", "trace-1234")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Header().Get("X-Request-ID") != "trace-1234" {
		t.Fatalf("request id = %q", rec.Header().Get("X-Request-ID"))
	}
}

func TestProbeSuccessIsDebug(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo}))
	handler := middleware.Wrap(logger, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	req := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	handler.ServeHTTP(httptest.NewRecorder(), req)
	if buf.Len() != 0 {
		t.Fatalf("health probe was logged at info: %s", buf.String())
	}
}

func TestPanicBecomesJSON(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	handler := middleware.Wrap(logger, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("secret-boom")
	}))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/health", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "secret-boom") {
		t.Fatalf("panic leaked to client: %s", rec.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "secret-boom") {
		t.Fatal("panic was not logged")
	}
}
