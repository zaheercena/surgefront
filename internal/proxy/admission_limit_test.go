package proxy

import (
	"context"
	"encoding/base64"
	"io"
	"log/slog"
	"testing"

	goredis "github.com/redis/go-redis/v9"

	"github.com/zaheercena/surgefront/internal/admission"
	"github.com/zaheercena/surgefront/internal/config"
	"github.com/zaheercena/surgefront/internal/queue"
)

func TestAdmissionLimitOverridesTheFile(t *testing.T) {
	doc := baseDocument("http://127.0.0.1:9", queuePolicy("line", "session", 5))
	gate, _, mini := mustStack(t, doc)
	if got, err := gate.AdmissionLimit("line"); err != nil || got != 5 {
		t.Fatalf("limit = %d %v", got, err)
	}
	if err := gate.SetAdmissionLimit(context.Background(), "line", 1); err != nil {
		t.Fatal(err)
	}
	if got, err := gate.AdmissionLimit("public"); err == nil || got != 0 {
		t.Fatalf("bypass policy = %d %v", got, err)
	}
	if err := gate.SetAdmissionLimit(context.Background(), "line", 0); err == nil {
		t.Fatal("expected an invalid limit to fail")
	}

	client := goredis.NewClient(&goredis.Options{Addr: mini.Addr(), MaxRetries: -1})
	t.Cleanup(func() { _ = client.Close() })
	stored, err := client.HGet(context.Background(), "sf:q:{line}:meta", "max_admitted").Result()
	if err != nil || stored != "1" {
		t.Fatalf("redis max_admitted = %q %v", stored, err)
	}
	cfg, err := Parse([]byte(doc), config.EnvDevelopment, true)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := admission.ParseKeys("test:" + base64.StdEncoding.EncodeToString(bytesRepeat()))
	if err != nil {
		t.Fatal(err)
	}
	restarted, err := New(cfg, queue.New(client), client, keys, slog.New(slog.NewTextHandler(io.Discard, nil)), config.EnvDevelopment, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := restarted.AdmissionLimit("line"); err != nil || got != 1 {
		t.Fatalf("restarted limit = %d %v", got, err)
	}
}
