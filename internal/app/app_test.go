package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/zaheercena/surgefront/internal/config"
	"github.com/zaheercena/surgefront/internal/logging"
	"github.com/zaheercena/surgefront/internal/testutil"
)

func TestMain(m *testing.M) {
	url, stop, err := testutil.StartPostgres()
	if err != nil {
		fmt.Fprintf(os.Stderr, "postgres: %v\n", err)
		os.Exit(1)
	}
	testDatabaseURL = url
	code := m.Run()
	if err := stop(); err != nil {
		fmt.Fprintf(os.Stderr, "stop postgres: %v\n", err)
		if code == 0 {
			code = 1
		}
	}
	os.Exit(code)
}

var testDatabaseURL string

func TestMigrateServeAndShutdown(t *testing.T) {
	rdb := miniredis.RunT(t)
	cfg, err := config.Load(config.MapLookup(map[string]string{
		"SURGEFRONT_ENV":                 "development",
		"SURGEFRONT_HTTP_ADDR":           "127.0.0.1:0",
		"SURGEFRONT_DATABASE_URL":        testDatabaseURL,
		"SURGEFRONT_REDIS_URL":           "redis://" + rdb.Addr() + "/0",
		"SURGEFRONT_LOG_LEVEL":           "info",
		"SURGEFRONT_DATABASE_MAX_CONNS":  "4",
		"SURGEFRONT_STARTUP_ATTEMPTS":    "3",
		"SURGEFRONT_STARTUP_BACKOFF":     "10ms",
		"SURGEFRONT_STARTUP_BACKOFF_MAX": "20ms",
		"SURGEFRONT_SHUTDOWN_TIMEOUT":    "2s",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Validate(config.Needs{Database: true, Redis: true}); err != nil {
		t.Fatal(err)
	}

	var logs bytes.Buffer
	logger := logging.New(&logs, cfg.Log.Level, "json")
	t.Cleanup(func() {
		if t.Failed() {
			t.Log(logs.String())
		}
	})
	application := New(cfg, logger)
	if err := application.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		errCh <- application.Serve(ctx)
	}()
	addr := waitBound(t, application, errCh)

	client := &http.Client{Timeout: 2 * time.Second}
	healthURL := "http://" + addr + "/api/v1/health"
	readyURL := "http://" + addr + "/api/v1/ready"
	health := getJSON(t, client, healthURL)
	if health["status"] != "ok" || health["version"] == "" {
		t.Fatalf("health = %#v", health)
	}
	ready := getJSON(t, client, readyURL)
	if ready["status"] != "ready" {
		t.Fatalf("ready = %#v", ready)
	}

	notFound, err := client.Get("http://" + addr + "/missing")
	if err != nil {
		t.Fatal(err)
	}
	notFound.Body.Close()
	if notFound.StatusCode != http.StatusNotFound {
		t.Fatalf("missing status = %d", notFound.StatusCode)
	}

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown timed out")
	}
	if _, err := client.Get(healthURL); err == nil {
		t.Fatal("server still accepted a request")
	}
}

func waitBound(t *testing.T, application *App, errCh <-chan error) string {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if addr := application.boundAddr(); addr != "" {
			return addr
		}
		select {
		case err := <-errCh:
			t.Fatalf("serve: %v", err)
		default:
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("server did not listen")
	return ""
}

func getJSON(t *testing.T, client *http.Client, url string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	var last error
	for time.Now().Before(deadline) {
		resp, err := client.Get(url)
		if err != nil {
			last = err
			time.Sleep(20 * time.Millisecond)
			continue
		}
		var body map[string]any
		decodeErr := json.NewDecoder(resp.Body).Decode(&body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s status = %d", url, resp.StatusCode)
		}
		if decodeErr != nil {
			t.Fatal(decodeErr)
		}
		return body
	}
	t.Fatal(last)
	return nil
}
