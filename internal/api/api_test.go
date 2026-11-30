package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/zaheercena/surgefront/internal/api"
	"github.com/zaheercena/surgefront/internal/health"
)

func TestHealthAndNotFound(t *testing.T) {
	handler := api.NewHandler(slog.New(slog.DiscardHandler), "dev", time.Second, nil)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/health", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("health status = %d", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["status"] != "ok" || body["version"] != "dev" {
		t.Fatalf("health = %#v", body)
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/health", nil))
	if rec.Code != http.StatusMethodNotAllowed || !strings.Contains(rec.Header().Get("Allow"), "GET") {
		t.Fatalf("status = %d allow = %q body = %s", rec.Code, rec.Header().Get("Allow"), rec.Body.String())
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/nope", nil))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "not_found") {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
}

func TestReadyHidesDependencyErrors(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	handler := api.NewHandler(logger, "dev", time.Second, []health.Checker{
		health.CheckFunc{Label: "postgres", Fn: func(context.Context) error { return nil }},
		health.CheckFunc{Label: "redis", Fn: func(context.Context) error {
			return errors.New("dial redis://app:supersecret@cache:6379/0: connection refused")
		}},
	})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/ready", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "supersecret") || strings.Contains(rec.Body.String(), "connection refused") {
		t.Fatalf("dependency error leaked: %s", rec.Body.String())
	}
	var body struct {
		Status string `json:"status"`
		Checks []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
		} `json:"checks"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Status != "not_ready" || len(body.Checks) != 2 || body.Checks[0].Status != "ok" || body.Checks[1].Status != "unavailable" {
		t.Fatalf("body = %#v", body)
	}
	if strings.Contains(logs.String(), "supersecret") {
		t.Fatalf("secret logged: %s", logs.String())
	}
}

func TestReadySucceeds(t *testing.T) {
	handler := api.NewHandler(slog.New(slog.DiscardHandler), "dev", time.Second, []health.Checker{
		health.CheckFunc{Label: "postgres", Fn: func(context.Context) error { return nil }},
		health.CheckFunc{Label: "redis", Fn: func(context.Context) error { return nil }},
	})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/ready", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"ready"`) {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	if _, err := io.ReadAll(rec.Body); err != nil {
		t.Fatal(err)
	}
}

func TestEmptyChecksAreNotReady(t *testing.T) {
	handler := api.NewHandler(slog.New(slog.DiscardHandler), "dev", time.Second, nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/ready", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d", rec.Code)
	}
}
