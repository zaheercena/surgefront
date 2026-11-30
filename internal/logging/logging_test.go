package logging_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/zaheercena/surgefront/internal/logging"
)

func TestRequestIDOnLogRecords(t *testing.T) {
	var buf bytes.Buffer
	logger := logging.New(&buf, slog.LevelInfo, "json")
	ctx := logging.WithRequestID(context.Background(), "abc12345")
	logger.InfoContext(ctx, "hello", "path", "/api/v1/health")

	var rec map[string]any
	if err := json.Unmarshal(buf.Bytes(), &rec); err != nil {
		t.Fatalf("unmarshal log: %v\n%s", err, buf.String())
	}
	if rec["msg"] != "hello" || rec["request_id"] != "abc12345" || rec["path"] != "/api/v1/health" {
		t.Fatalf("log record = %#v", rec)
	}
}

func TestRedact(t *testing.T) {
	in := "dial postgres://surgefront:supersecret@db.internal:5432/surgefront?password=s3cret and redis://:topsecret@cache/0"
	out := logging.Redact(in)
	for _, secret := range []string{"supersecret", "topsecret", "s3cret"} {
		if strings.Contains(out, secret) {
			t.Fatalf("redacted text still contains %s: %s", secret, out)
		}
	}
	if !strings.Contains(out, "REDACTED") || !strings.Contains(out, "db.internal") {
		t.Fatalf("redacted text = %s", out)
	}
}
