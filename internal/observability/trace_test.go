package observability

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestTraceparentRoundTrip(t *testing.T) {
	traceID, spanID, parent := Begin("not a header")
	if parent != "" || len(traceID) != 32 || len(spanID) != 16 {
		t.Fatalf("new span = %s %s %s", traceID, spanID, parent)
	}
	header := Traceparent(traceID, spanID)
	nextTrace, nextSpan, nextParent := Begin(header)
	if nextTrace != traceID || nextParent != spanID || len(nextSpan) != 16 {
		t.Fatalf("continued = %s %s parent %s", nextTrace, nextSpan, nextParent)
	}
	if _, _, ok := parseTraceparent("00-00000000000000000000000000000000-0000000000000000-01"); ok {
		t.Fatal("all-zero traceparent was accepted")
	}
}

func TestOTLPExport(t *testing.T) {
	got := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/traces" || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("request = %s %s", r.URL.Path, r.Header.Get("Content-Type"))
		}
		body, _ := io.ReadAll(r.Body)
		got <- string(body)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	if err := Configure("", "http://user:pass@"+srv.Listener.Addr().String()); err == nil {
		t.Fatal("userinfo was accepted")
	}
	if err := Configure("", srv.URL); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = Configure("", "") })
	Export(Span{
		TraceID: strings.Repeat("ab", 16),
		SpanID:  strings.Repeat("cd", 8),
		Name:    "http",
		Start:   time.Unix(0, 10),
		End:     time.Unix(0, 20),
		Status:  204,
		Method:  "GET",
		Route:   "/api/v1/health",
	})
	select {
	case body := <-got:
		if !strings.Contains(body, `"service.name"`) || !strings.Contains(body, "/api/v1/health") || strings.Contains(body, "session") {
			t.Fatalf("export = %s", body)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("span was not exported")
	}
}
