package cli_test

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/zaheercena/surgefront/internal/cli"
	"github.com/zaheercena/surgefront/internal/config"
)

func TestVersionAndUsage(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := cli.Run([]string{"version"}, &stdout, &stderr, config.MapLookup(nil)); code != 0 {
		t.Fatalf("code = %d", code)
	}
	if !strings.Contains(stdout.String(), "surgefront dev") {
		t.Fatalf("stdout = %s", stdout.String())
	}
	stdout.Reset()
	if code := cli.Run([]string{"help"}, &stdout, &stderr, nil); code != 0 || !strings.Contains(stdout.String(), "migrate") {
		t.Fatalf("help code = %d stdout = %s", code, stdout.String())
	}
	if code := cli.Run(nil, io.Discard, &stderr, nil); code != 2 {
		t.Fatalf("no args code = %d", code)
	}
	if code := cli.Run([]string{"nope"}, io.Discard, &stderr, nil); code != 2 {
		t.Fatalf("unknown code = %d", code)
	}
}

func TestServeRejectsMissingConfigAndRefusedDatabase(t *testing.T) {
	var stderr bytes.Buffer
	code := cli.Run([]string{"serve"}, io.Discard, &stderr, config.MapLookup(nil))
	if code != 1 || !strings.Contains(stderr.String(), "SURGEFRONT_DATABASE_URL") {
		t.Fatalf("code = %d stderr = %s", code, stderr.String())
	}

	stderr.Reset()
	code = cli.Run([]string{"serve", "extra"}, io.Discard, &stderr, config.MapLookup(nil))
	if code != 2 {
		t.Fatalf("code = %d", code)
	}

	stderr.Reset()
	start := time.Now()
	code = cli.Run([]string{"serve"}, io.Discard, &stderr, config.MapLookup(map[string]string{
		"SURGEFRONT_ENV":                      "development",
		"SURGEFRONT_DATABASE_URL":             "postgres://surgefront:surgefront@127.0.0.1:1/surgefront?sslmode=disable",
		"SURGEFRONT_REDIS_URL":                "redis://127.0.0.1:1/0",
		"SURGEFRONT_DATABASE_CONNECT_TIMEOUT": "200ms",
		"SURGEFRONT_REDIS_DIAL_TIMEOUT":       "200ms",
		"SURGEFRONT_STARTUP_ATTEMPTS":         "1",
		"SURGEFRONT_STARTUP_BACKOFF":          "1ms",
		"SURGEFRONT_STARTUP_BACKOFF_MAX":      "1ms",
		"SURGEFRONT_LOG_FORMAT":               "text",
	}))
	if code != 1 {
		t.Fatalf("code = %d stderr = %s", code, stderr.String())
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("refused connection took too long")
	}
}

func TestHealthCommand(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/health" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	var stderr bytes.Buffer
	code := cli.Run([]string{"health", "--url", srv.URL + "/api/v1/health"}, io.Discard, &stderr, config.MapLookup(map[string]string{
		"SURGEFRONT_DATABASE_URL": "not a url",
	}))
	if code != 0 {
		t.Fatalf("code = %d stderr = %s", code, stderr.String())
	}

	stderr.Reset()
	code = cli.Run([]string{"health", "--url", "file:///etc/passwd"}, io.Discard, &stderr, nil)
	if code != 2 {
		t.Fatalf("code = %d", code)
	}

	stderr.Reset()
	code = cli.Run([]string{"health", "--url", "http://127.0.0.1:1/api/v1/health", "--timeout", "200ms"}, io.Discard, &stderr, nil)
	if code != 1 {
		t.Fatalf("code = %d stderr = %s", code, stderr.String())
	}
}
