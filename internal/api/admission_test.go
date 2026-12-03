package api

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestAdmissionRoutesRequireTheToken(t *testing.T) {
	limits := &stubLimits{n: 20}
	handler := NewServer(slog.New(slog.NewTextHandler(io.Discard, nil)), "test", time.Second, nil, nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/proxy/queues/line", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("disabled = %d", rec.Code)
	}
	EnableAdmission(handler, "0123456789abcdef", limits)

	denied := httptest.NewRecorder()
	handler.ServeHTTP(denied, httptest.NewRequest(http.MethodGet, "/api/v1/proxy/queues/line", nil))
	if denied.Code != http.StatusUnauthorized {
		t.Fatalf("denied = %d", denied.Code)
	}

	req := httptest.NewRequest(http.MethodPut, "/api/v1/proxy/queues/line", bytes.NewBufferString(`{"max_admitted":40}`))
	req.Header.Set("Authorization", "Bearer 0123456789abcdef")
	updated := httptest.NewRecorder()
	handler.ServeHTTP(updated, req)
	if updated.Code != http.StatusOK || limits.n != 40 {
		t.Fatalf("update = %d body %s limit %d", updated.Code, updated.Body.String(), limits.n)
	}

	got := httptest.NewRecorder()
	read := httptest.NewRequest(http.MethodGet, "/api/v1/proxy/queues/line", nil)
	read.Header.Set("Authorization", "Bearer 0123456789abcdef")
	handler.ServeHTTP(got, read)
	if got.Code != http.StatusOK || !bytes.Contains(got.Body.Bytes(), []byte(`"max_admitted":40`)) {
		t.Fatalf("read = %d %s", got.Code, got.Body.String())
	}
}

type stubLimits struct{ n int }

func (s *stubLimits) AdmissionLimit(string) (int, error) { return s.n, nil }

func (s *stubLimits) SetAdmissionLimit(_ context.Context, _ string, max int) error {
	s.n = max
	return nil
}
