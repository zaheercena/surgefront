package surgefront

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNewRejectsUnsafeBaseURL(t *testing.T) {
	for _, raw := range []string{
		"",
		"ftp://surgefront.example",
		"http://user:secret@127.0.0.1:8080",
		"http://127.0.0.1:8080/api?token=secret",
		"http://127.0.0.1:8080/#fragment",
		"http://127.0.0.1:8080/prefix",
	} {
		if _, err := New(raw, ""); err == nil {
			t.Fatalf("accepted %q", raw)
		}
	}
	client, err := New("http://127.0.0.1:8080/", "sf_test")
	if err != nil {
		t.Fatal(err)
	}
	if client.baseURL != "http://127.0.0.1:8080" {
		t.Fatalf("base = %s", client.baseURL)
	}
}

func TestHealthDoesNotSendKey(t *testing.T) {
	const key = "sf_abcdef12_secret-value"
	var gotAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if r.URL.Path != "/api/v1/health" {
			t.Errorf("path = %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"ok","version":"dev"}`+"\n")
	}))
	defer server.Close()

	client, err := New(server.URL, key)
	if err != nil {
		t.Fatal(err)
	}
	health, err := client.Health(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if health.Status != "ok" || health.Version != "dev" {
		t.Fatalf("health = %+v", health)
	}
	if gotAuth != "" {
		t.Fatalf("health sent authorization")
	}
}

func TestReadyNotReady(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, `{"status":"not_ready","checks":[{"name":"redis","status":"unavailable"}]}`+"\n")
	}))
	defer server.Close()
	client, err := New(server.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	ready, err := client.Ready(context.Background())
	if ready.Status != "not_ready" || len(ready.Checks) != 1 || ready.Checks[0].Name != "redis" {
		t.Fatalf("ready = %+v", ready)
	}
	var api *APIError
	if !errors.As(err, &api) || api.Status != 503 || api.Code != "not_ready" {
		t.Fatalf("err = %v", err)
	}
}

func TestJoinAndStatus(t *testing.T) {
	const key = "sf_abcdef12_secret-value"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+key {
			t.Errorf("authorization missing")
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.RequestURI() {
		case "/api/v1/queue/join":
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"decision":"queued","policy_id":"p1","session_id":"sess/1","position":4}`+"\n")
		case "/api/v1/queue/status/sess%2F1?policy_id=p1":
			_, _ = io.WriteString(w, `{"decision":"waiting","policy_id":"p1","session_id":"sess/1","position":3}`+"\n")
		default:
			t.Errorf("%s %s", r.Method, r.URL.RequestURI())
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client, err := New(server.URL, key)
	if err != nil {
		t.Fatal(err)
	}
	joined, err := client.Join(context.Background(), JoinRequest{Host: "shop.example.com", Path: "/generate", Method: "POST"})
	if err != nil {
		t.Fatal(err)
	}
	if joined.HTTPStatus != 202 || joined.Decision != "queued" || joined.SessionID != "sess/1" || joined.Position != 4 {
		t.Fatalf("join = %+v", joined)
	}
	status, err := client.QueueStatus(context.Background(), "p1", "sess/1")
	if err != nil {
		t.Fatal(err)
	}
	if status.Position != 3 || status.Decision != "waiting" {
		t.Fatalf("status = %+v", status)
	}
}

func TestRejectedDoesNotEchoKey(t *testing.T) {
	const key = "sf_abcdef12_secret-value"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"error":{"code":"rejected","message":"rejected"}}`+"\n")
	}))
	defer server.Close()
	client, err := New(server.URL, key)
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.Join(context.Background(), JoinRequest{Host: "shop.example.com"})
	if err == nil || strings.Contains(err.Error(), key) || strings.Contains(err.Error(), "secret-value") {
		t.Fatalf("err = %v", err)
	}
	var api *APIError
	if !errors.As(err, &api) || api.Code != "rejected" || api.Status != 403 {
		t.Fatalf("err = %#v", err)
	}
}

func TestAuthenticatedCallRequiresKey(t *testing.T) {
	client, err := New("http://127.0.0.1:9", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Principal(context.Background()); err == nil || !strings.Contains(err.Error(), "api key") {
		t.Fatalf("err = %v", err)
	}
}

func TestDoQueues(t *testing.T) {
	const key = "sf_abcdef12_secret-value"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+key {
			t.Errorf("authorization missing")
		}
		_, _ = io.WriteString(w, `{"data":[]}`+"\n")
	}))
	defer server.Close()
	client, err := New(server.URL, key)
	if err != nil {
		t.Fatal(err)
	}
	status, body, err := client.Do(context.Background(), http.MethodGet, "/api/v1/queues", nil)
	if err != nil || status != 200 || !strings.Contains(string(body), `"data"`) {
		t.Fatalf("status=%d err=%v body=%s", status, err, body)
	}
}
