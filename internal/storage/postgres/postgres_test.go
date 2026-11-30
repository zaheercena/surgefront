package postgres_test

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/zaheercena/surgefront/internal/config"
	"github.com/zaheercena/surgefront/internal/storage/postgres"
)

func TestParseErrorIsNotRetried(t *testing.T) {
	cfg := fastStartup()
	cfg.Database.URL = "http://example.com/not-postgres"
	start := time.Now()
	_, err := postgres.Connect(context.Background(), discardLogger(), cfg.Database, cfg.Startup)
	if err == nil || !strings.Contains(err.Error(), "parse database url") {
		t.Fatalf("err = %v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("parse errors must not be retried")
	}
}

func TestConnectionRefused(t *testing.T) {
	cfg := fastStartup()
	cfg.Database.URL = "postgres://surgefront:surgefront@127.0.0.1:1/surgefront?sslmode=disable"
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err := postgres.OpenPool(ctx, discardLogger(), cfg.Database, cfg.Startup)
	if err == nil {
		t.Fatal("expected connection error")
	}
}

func fastStartup() config.Config {
	cfg, err := config.Load(config.MapLookup(map[string]string{
		"SURGEFRONT_ENV":                      "development",
		"SURGEFRONT_DATABASE_URL":             "postgres://surgefront:surgefront@127.0.0.1:5432/surgefront?sslmode=disable",
		"SURGEFRONT_DATABASE_CONNECT_TIMEOUT": "200ms",
		"SURGEFRONT_STARTUP_ATTEMPTS":         "1",
		"SURGEFRONT_STARTUP_BACKOFF":          "1ms",
		"SURGEFRONT_STARTUP_BACKOFF_MAX":      "1ms",
	}))
	if err != nil {
		panic(err)
	}
	return cfg
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}
