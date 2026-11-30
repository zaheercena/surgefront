package redis_test

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/zaheercena/surgefront/internal/config"
	"github.com/zaheercena/surgefront/internal/storage/redis"
)

func TestPing(t *testing.T) {
	srv := miniredis.RunT(t)
	cfg := baseConfig(t, "redis://"+srv.Addr()+"/0")
	client, err := redis.Connect(context.Background(), discardLogger(), cfg.Redis, cfg.Startup)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	if err := client.Ping(context.Background()).Err(); err != nil {
		t.Fatal(err)
	}
}

func TestParseErrorIsNotRetried(t *testing.T) {
	cfg := baseConfig(t, "http://example.com")
	start := time.Now()
	_, err := redis.Connect(context.Background(), discardLogger(), cfg.Redis, cfg.Startup)
	if err == nil || !strings.Contains(err.Error(), "parse redis url") {
		t.Fatalf("err = %v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("parse errors must not be retried")
	}
}

func TestConnectionRefused(t *testing.T) {
	cfg := baseConfig(t, "redis://127.0.0.1:1/0")
	cfg.Redis.DialTimeout = 200 * time.Millisecond
	cfg.Startup.Attempts = 1
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err := redis.Connect(ctx, discardLogger(), cfg.Redis, cfg.Startup)
	if err == nil {
		t.Fatal("expected connection error")
	}
}

func baseConfig(t *testing.T, redisURL string) config.Config {
	t.Helper()
	cfg, err := config.Load(config.MapLookup(map[string]string{
		"SURGEFRONT_ENV":                 "development",
		"SURGEFRONT_REDIS_URL":           redisURL,
		"SURGEFRONT_REDIS_DIAL_TIMEOUT":  "1s",
		"SURGEFRONT_STARTUP_ATTEMPTS":    "2",
		"SURGEFRONT_STARTUP_BACKOFF":     "1ms",
		"SURGEFRONT_STARTUP_BACKOFF_MAX": "1ms",
	}))
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}
