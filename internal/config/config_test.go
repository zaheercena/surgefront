package config_test

import (
	"strings"
	"testing"
	"time"

	"github.com/zaheercena/surgefront/internal/config"
)

func TestLoadDefaultsRequireProductionDependencies(t *testing.T) {
	cfg, err := config.Load(config.MapLookup(nil))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Env != config.EnvProduction || cfg.HTTP.Addr != ":8080" || cfg.Log.Format != "json" {
		t.Fatalf("defaults = %+v", cfg)
	}
	if cfg.HTTP.ReadHeaderTimeout != 5*time.Second || cfg.Startup.Attempts != 10 || cfg.QueueCleanupInterval != 30*time.Second {
		t.Fatalf("timeouts = %+v startup = %+v cleanup = %s", cfg.HTTP, cfg.Startup, cfg.QueueCleanupInterval)
	}
	if err := cfg.Validate(config.Needs{Database: true, Redis: true}); err == nil {
		t.Fatal("expected missing dependency URLs")
	}
}

func TestDevelopmentComposeConfig(t *testing.T) {
	cfg, err := config.Load(config.MapLookup(map[string]string{
		"SURGEFRONT_ENV":          "development",
		"SURGEFRONT_DATABASE_URL": "postgres://surgefront:surgefront@postgres:5432/surgefront?sslmode=disable",
		"SURGEFRONT_REDIS_URL":    "redis://redis:6379/0",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Validate(config.Needs{Database: true, Redis: true}); err != nil {
		t.Fatal(err)
	}
}

func TestProductionTransportPolicy(t *testing.T) {
	base := map[string]string{
		"SURGEFRONT_ENV":          "production",
		"SURGEFRONT_DATABASE_URL": "postgres://app:correct-horse-battery@db.internal:5432/surgefront?sslmode=verify-full",
		"SURGEFRONT_REDIS_URL":    "rediss://app:correct-horse-battery@redis.internal:6379/0",
	}
	cfg, err := config.Load(config.MapLookup(base))
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Validate(config.Needs{Database: true, Redis: true}); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		key  string
		val  string
		flag string
	}{
		{name: "plaintext database", key: "SURGEFRONT_DATABASE_URL", val: "postgres://app:correct-horse-battery@db.internal:5432/surgefront?sslmode=disable"},
		{name: "prefer database", key: "SURGEFRONT_DATABASE_URL", val: "postgres://app:correct-horse-battery@db.internal:5432/surgefront?sslmode=prefer"},
		{name: "missing sslmode", key: "SURGEFRONT_DATABASE_URL", val: "postgres://app:correct-horse-battery@db.internal:5432/surgefront"},
		{name: "dev database password", key: "SURGEFRONT_DATABASE_URL", val: "postgres://app:surgefront@db.internal:5432/surgefront?sslmode=require"},
		{name: "plaintext redis", key: "SURGEFRONT_REDIS_URL", val: "redis://app:correct-horse-battery@redis.internal:6379/0"},
		{name: "redis without password", key: "SURGEFRONT_REDIS_URL", val: "rediss://redis.internal:6379/0"},
		{name: "dev redis password", key: "SURGEFRONT_REDIS_URL", val: "rediss://app:password@redis.internal:6379/0"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			values := clone(base)
			values[tc.key] = tc.val
			cfg, err := config.Load(config.MapLookup(values))
			if err != nil {
				t.Fatal(err)
			}
			if err := cfg.Validate(config.Needs{Database: true, Redis: true}); err == nil {
				t.Fatal("expected policy rejection")
			}
		})
	}
}

func TestProductionInsecureOverrideStillRejectsDevPassword(t *testing.T) {
	values := map[string]string{
		"SURGEFRONT_ENV":               "production",
		"SURGEFRONT_INSECURE_DATABASE": "true",
		"SURGEFRONT_INSECURE_REDIS":    "true",
		"SURGEFRONT_DATABASE_URL":      "postgres://app:surgefront@db.internal:5432/surgefront?sslmode=disable",
		"SURGEFRONT_REDIS_URL":         "redis://redis.internal:6379/0",
	}
	cfg, err := config.Load(config.MapLookup(values))
	if err != nil {
		t.Fatal(err)
	}
	err = cfg.Validate(config.Needs{Database: true, Redis: true})
	if err == nil || !strings.Contains(err.Error(), "development password") {
		t.Fatalf("err = %v", err)
	}

	values["SURGEFRONT_DATABASE_URL"] = "postgres://app:correct-horse-battery@db.internal:5432/surgefront?sslmode=disable"
	cfg, err = config.Load(config.MapLookup(values))
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Validate(config.Needs{Database: true, Redis: true}); err != nil {
		t.Fatal(err)
	}
}

func TestInvalidValues(t *testing.T) {
	cases := map[string]string{
		"SURGEFRONT_ENV":                 "staging",
		"SURGEFRONT_HTTP_ADDR":           "8080",
		"SURGEFRONT_LOG_LEVEL":           "verbose",
		"SURGEFRONT_LOG_FORMAT":          "yaml",
		"SURGEFRONT_DATABASE_MAX_CONNS":  "0",
		"SURGEFRONT_STARTUP_ATTEMPTS":    "0",
		"SURGEFRONT_READ_HEADER_TIMEOUT": "0s",
		"SURGEFRONT_DATABASE_URL":        "",
	}
	for key, val := range cases {
		t.Run(key, func(t *testing.T) {
			_, err := config.Load(config.MapLookup(map[string]string{key: val}))
			if err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestMetricsAndTraceConfig(t *testing.T) {
	cfg, err := config.Load(config.MapLookup(map[string]string{
		"SURGEFRONT_METRICS_TOKEN": "0123456789abcdef",
		"SURGEFRONT_OTLP_ENDPOINT": "https://collector.example.com/v1/",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MetricsToken != "0123456789abcdef" || cfg.OTLPEndpoint != "https://collector.example.com/v1" {
		t.Fatalf("cfg = %+v", cfg)
	}
	for _, values := range []map[string]string{
		{"SURGEFRONT_METRICS_TOKEN": "short"},
		{"SURGEFRONT_OTLP_ENDPOINT": "https://user:pass@collector.example.com"},
		{"SURGEFRONT_OTLP_ENDPOINT": "https://collector.example.com/v1?x=1"},
	} {
		if _, err := config.Load(config.MapLookup(values)); err == nil {
			t.Fatalf("expected error for %v", values)
		}
	}
}

func TestReadTimeoutMustCoverHeaderTimeout(t *testing.T) {
	_, err := config.Load(config.MapLookup(map[string]string{
		"SURGEFRONT_READ_HEADER_TIMEOUT": "10s",
		"SURGEFRONT_READ_TIMEOUT":        "5s",
	}))
	if err == nil || !strings.Contains(err.Error(), "SURGEFRONT_READ_TIMEOUT") {
		t.Fatalf("err = %v", err)
	}
}

func TestMigrateDoesNotRequireRedis(t *testing.T) {
	cfg, err := config.Load(config.MapLookup(map[string]string{
		"SURGEFRONT_ENV":          "development",
		"SURGEFRONT_DATABASE_URL": "postgres://surgefront:surgefront@127.0.0.1:5432/surgefront?sslmode=disable",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Validate(config.Needs{Database: true}); err != nil {
		t.Fatal(err)
	}
}

func TestQueueCleanupInterval(t *testing.T) {
	cfg, err := config.Load(config.MapLookup(map[string]string{
		"SURGEFRONT_QUEUE_CLEANUP_INTERVAL": "0",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.QueueCleanupInterval != 0 {
		t.Fatalf("interval = %s", cfg.QueueCleanupInterval)
	}
	if _, err := config.Load(config.MapLookup(map[string]string{
		"SURGEFRONT_QUEUE_CLEANUP_INTERVAL": "500ms",
	})); err == nil {
		t.Fatal("expected interval below 1s to fail")
	}
}

func TestRedactURL(t *testing.T) {
	got := config.RedactURL("postgres://surgefront:supersecret@db.internal:5432/surgefront?sslmode=require")
	if strings.Contains(got, "supersecret") || strings.Contains(got, "surgefront:") {
		t.Fatalf("redacted = %s", got)
	}
	if !strings.Contains(got, "db.internal") || !strings.Contains(got, "surgefront") {
		t.Fatalf("redacted = %s", got)
	}
	if config.RedactURL("not a url") != "redacted" {
		t.Fatal("invalid URLs must not be returned")
	}
}

func clone(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
