package observability

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMetricsTextAndToken(t *testing.T) {
	reg := NewRegistry()
	reg.Request("admitted")
	reg.Request("no-such-result")
	reg.ProxyDuration(0.01)
	reg.Wait(1.5)
	reg.Redis("join", nil)
	reg.Redis("join", errString("down"))
	reg.Validation("valid")
	reg.Queue("gate", 4, 1)
	reg.Queue("bad id", 1, 1)
	text := reg.Text()
	for _, want := range []string{
		"surgefront_requests_total{result=\"admitted\"} 1",
		"surgefront_requests_total{result=\"error\"} 1",
		"surgefront_requests_admitted_total 1",
		"surgefront_proxy_request_duration_seconds_bucket{le=\"0.01\"} 1",
		"surgefront_proxy_request_duration_seconds_bucket{le=\"+Inf\"} 1",
		"surgefront_wait_duration_seconds_count 1",
		"surgefront_redis_operations_total{op=\"join\",result=\"ok\"} 1",
		"surgefront_redis_operations_total{op=\"join\",result=\"error\"} 1",
		"surgefront_admission_validation_total{result=\"valid\"} 1",
		"surgefront_queue_size{queue=\"gate\"} 4",
		"surgefront_active_sessions{queue=\"gate\"} 1",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %s\n%s", want, text)
		}
	}
	if strings.Contains(text, "bad id") {
		t.Fatalf("unsafe queue id leaked:\n%s", text)
	}

	if err := Configure("metrics-token-value", ""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = Configure("", "") })
	denied := httptest.NewRecorder()
	ServeHTTP(denied, httptest.NewRequest(http.MethodGet, "/api/v1/metrics", nil))
	if denied.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous = %d", denied.Code)
	}
	ok := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/metrics", nil)
	req.Header.Set("Authorization", "Bearer metrics-token-value")
	ServeHTTP(ok, req)
	if ok.Code != http.StatusOK || !strings.Contains(ok.Body.String(), "surgefront_requests_total") {
		t.Fatalf("authed = %d %s", ok.Code, ok.Body.String())
	}
}

func TestQueueSeriesCap(t *testing.T) {
	reg := NewRegistry()
	for i := 0; i < maxQueues+2; i++ {
		reg.Queue("q"+string(rune('a'+(i%26)))+itoa(i), 1, 0)
	}
	reg.mu.Lock()
	n := len(reg.queues)
	reg.mu.Unlock()
	if n != maxQueues || reg.queueDrop.Load() != 2 {
		t.Fatalf("series = %d dropped = %d", n, reg.queueDrop.Load())
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [8]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
