package proxy

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"

	"github.com/zaheercena/surgefront/internal/admission"
	"github.com/zaheercena/surgefront/internal/config"
	"github.com/zaheercena/surgefront/internal/middleware"
	"github.com/zaheercena/surgefront/internal/queue"
)

func TestProxyEnforcesRoutesAndAdmission(t *testing.T) {
	var mu sync.Mutex
	var hits []recorded
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits = append(hits, recorded{
			Path:   r.URL.Path,
			Host:   r.Host,
			XFF:    r.Header.Get("X-Forwarded-For"),
			Cookie: r.Header.Get("Cookie"),
			From:   r.Header.Get("X-From"),
		})
		mu.Unlock()
		w.Header().Set("X-Origin-Internal", "secret")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("origin"))
	}))
	t.Cleanup(origin.Close)

	gate := newGate(t, origin.URL, `
version: 1
allow_loopback_upstreams: true
trusted_proxies: ["10.0.0.0/8"]
dial_timeout: 1s
response_header_timeout: 2s
request_timeout: 5s
upstreams:
  - name: origin
    url: ORIGIN
    request_headers:
      set:
        X-From: surgefront
    response_headers:
      remove: [X-Origin-Internal]
policies:
  - name: public
    action: bypass
  - name: deny
    action: reject
  - name: gate
    action: queue
    discipline: fifo
    capacity: 10
    admission_count: 100
    admission_window: 1s
    max_admitted: 1
    session_ttl: 30s
    admission_ttl: 30s
    token_ttl: 30s
  - name: once
    action: queue
    replay: single_use
    discipline: fifo
    capacity: 10
    admission_count: 100
    admission_window: 1s
    max_admitted: 5
    session_ttl: 30s
    admission_ttl: 30s
    token_ttl: 30s
  - name: openfail
    action: queue
    on_error: open
    discipline: fifo
    capacity: 10
    admission_count: 100
    admission_window: 1s
    max_admitted: 5
    session_ttl: 30s
    admission_ttl: 30s
domains:
  - host: shop.example.com
    upstream: origin
    default_policy: public
    routes:
      - path: /limited
        match: exact
        methods: [GET, HEAD]
        policy: gate
      - path: /checkout
        match: prefix
        policy: gate
      - path: /once
        match: exact
        policy: once
      - path: /open
        match: exact
        policy: openfail
      - path: /private
        match: exact
        policy: deny
  - host: api.example.com
    upstream: origin
    default_policy: deny
`)

	if rec := call(gate, http.MethodGet, "unknown.example", "/", ""); rec.Code != http.StatusMisdirectedRequest || errorCode(t, rec) != "unknown_host" {
		t.Fatalf("unknown host = %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(gate, http.MethodGet, "shop.example.com", "/checkout/../admin", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("traversal = %d", rec.Code)
	}
	if rec := call(gate, http.MethodGet, "api.example.com", "/", ""); rec.Code != http.StatusForbidden || errorCode(t, rec) != "rejected" {
		t.Fatalf("other domain = %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(gate, http.MethodGet, "shop.example.com", "/private", ""); rec.Code != http.StatusForbidden {
		t.Fatalf("reject = %d", rec.Code)
	}

	bypass := call(gate, http.MethodGet, "shop.example.com", "/catalog", "sf_session=session-00000001; app=yes")
	if bypass.Code != http.StatusOK || bypass.Body.String() != "origin" {
		t.Fatalf("bypass = %d %s", bypass.Code, bypass.Body.String())
	}
	if bypass.Header().Get("X-Origin-Internal") != "" {
		t.Fatal("internal response header was forwarded")
	}
	if bypass.Header().Get("Cache-Control") == "no-store" {
		t.Fatal("proxy forced no-store onto the origin response")
	}

	first := call(gate, http.MethodGet, "shop.example.com", "/limited", "")
	if first.Code != http.StatusOK {
		t.Fatalf("first admission = %d %s", first.Code, first.Body.String())
	}
	second := call(gate, http.MethodGet, "shop.example.com", "/limited", "")
	if second.Code != http.StatusServiceUnavailable || errorCode(t, second) != "queued" {
		t.Fatalf("second = %d %s", second.Code, second.Body.String())
	}
	if !strings.Contains(second.Header().Get("Set-Cookie"), "sf_session=") {
		t.Fatalf("waiting response cookies = %s", second.Header().Values("Set-Cookie"))
	}
	post := call(gate, http.MethodPost, "shop.example.com", "/limited", "")
	if post.Code != http.StatusOK {
		t.Fatalf("method fallthrough = %d", post.Code)
	}
	child := call(gate, http.MethodGet, "shop.example.com", "/limited/extra", "")
	if child.Code != http.StatusOK {
		t.Fatalf("exact route swallowed a child path: %d", child.Code)
	}
	prefix := call(gate, http.MethodGet, "shop.example.com", "/checkout/cart", "")
	if prefix.Code != http.StatusServiceUnavailable || errorCode(t, prefix) != "queued" {
		t.Fatalf("prefix = %d %s", prefix.Code, prefix.Body.String())
	}
	near := call(gate, http.MethodGet, "shop.example.com", "/checkout-evil", "")
	if near.Code != http.StatusOK {
		t.Fatalf("prefix lookalike = %d", near.Code)
	}

	once := call(gate, http.MethodGet, "shop.example.com", "/once", "")
	if once.Code != http.StatusOK {
		t.Fatalf("single use admission = %d %s", once.Code, once.Body.String())
	}
	replay := call(gate, http.MethodGet, "shop.example.com", "/once", cookieHeader(once))
	if replay.Code != http.StatusForbidden || errorCode(t, replay) != "replayed" {
		t.Fatalf("replay = %d %s", replay.Code, replay.Body.String())
	}

	mu.Lock()
	got := append([]recorded(nil), hits...)
	mu.Unlock()
	if len(got) == 0 || got[0].From != "surgefront" || got[0].Host != strings.TrimPrefix(origin.URL, "http://") {
		t.Fatalf("origin request = %+v", got)
	}
	if got[0].Cookie != "app=yes" || strings.Contains(got[0].Cookie, "sf_session") {
		t.Fatalf("cookie forwarded = %q", got[0].Cookie)
	}
	if got[0].XFF != "203.0.113.8" {
		t.Fatalf("untrusted xff = %q", got[0].XFF)
	}
	trusted := callWith(gate, http.MethodGet, "shop.example.com", "/catalog", "", "10.1.2.3:50", map[string]string{
		"X-Forwarded-For":   "198.51.100.20",
		"X-Forwarded-Proto": "https",
	})
	if trusted.Code != http.StatusOK {
		t.Fatal(trusted.Body.String())
	}
	mu.Lock()
	last := hits[len(hits)-1]
	mu.Unlock()
	if last.XFF != "198.51.100.20, 10.1.2.3" {
		t.Fatalf("trusted xff = %q", last.XFF)
	}
}

func TestAdmissionSurvivesRefreshAndNotRevocation(t *testing.T) {
	originHits := 0
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		originHits++
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(origin.Close)
	gate, eng := newGateEngine(t, origin.URL, queuePolicy("refresh", "session", 1))
	first := call(gate, http.MethodGet, "shop.example.com", "/refresh", "")
	if first.Code != http.StatusNoContent {
		t.Fatalf("first = %d %s", first.Code, first.Body.String())
	}
	again := call(gate, http.MethodGet, "shop.example.com", "/refresh", cookieHeader(first))
	if again.Code != http.StatusNoContent || originHits != 2 {
		t.Fatalf("refresh = %d hits=%d body=%s", again.Code, originHits, again.Body.String())
	}
	waiting := call(gate, http.MethodGet, "shop.example.com", "/refresh", "")
	if waiting.Code != http.StatusServiceUnavailable || originHits != 2 {
		t.Fatalf("second visitor = %d hits=%d %s", waiting.Code, originHits, waiting.Body.String())
	}
	sid := cookieValue(first, "sf_session")
	if _, err := eng.Leave(context.Background(), "refresh", sid); err != nil {
		t.Fatal(err)
	}
	revoked := call(gate, http.MethodGet, "shop.example.com", "/refresh", cookieHeader(first))
	if revoked.Code != http.StatusServiceUnavailable || originHits != 2 {
		t.Fatalf("revoked token was proxied: %d hits=%d %s", revoked.Code, originHits, revoked.Body.String())
	}
}

func TestFailClosedWhenRedisIsDown(t *testing.T) {
	hits := 0
	origin := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits++ }))
	t.Cleanup(origin.Close)
	gate, _, rdb := newStack(t, origin.URL, queuePolicy("gate", "session", 5))
	rdb.Close()
	rec := call(gate, http.MethodGet, "shop.example.com", "/gate", "")
	if rec.Code != http.StatusServiceUnavailable || hits != 0 {
		t.Fatalf("status=%d hits=%d body=%s", rec.Code, hits, rec.Body.String())
	}
}

func TestFailOpenProxiesWhenAllowed(t *testing.T) {
	hits := 0
	origin := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits++ }))
	t.Cleanup(origin.Close)
	gate, _, rdb := newStack(t, origin.URL, queuePolicy("openfail", "session", 5)+"    on_error: open\n")
	rdb.Close()
	rec := call(gate, http.MethodGet, "shop.example.com", "/openfail", "")
	if rec.Code != http.StatusOK || hits != 1 {
		t.Fatalf("status=%d hits=%d body=%s", rec.Code, hits, rec.Body.String())
	}
}

func TestUpstreamHealthFailClosed(t *testing.T) {
	var user, probe int
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			probe++
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		user++
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(origin.Close)
	gate := newGate(t, origin.URL, `
version: 1
allow_loopback_upstreams: true
dial_timeout: 1s
response_header_timeout: 2s
upstreams:
  - name: origin
    url: ORIGIN
    health_path: /healthz
    health_interval: 1s
policies:
  - name: public
    action: bypass
domains:
  - host: shop.example.com
    upstream: origin
    default_policy: public
`)
	rec := call(gate, http.MethodGet, "shop.example.com", "/health", "")
	if rec.Code != http.StatusServiceUnavailable || errorCode(t, rec) != "upstream_unavailable" || user != 0 || probe == 0 {
		t.Fatalf("status=%d user=%d probe=%d body=%s", rec.Code, user, probe, rec.Body.String())
	}
}

func TestQueueFullAndForgedToken(t *testing.T) {
	hits := 0
	origin := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits++ }))
	t.Cleanup(origin.Close)
	gate := newGate(t, origin.URL, `
version: 1
allow_loopback_upstreams: true
dial_timeout: 1s
response_header_timeout: 2s
upstreams:
  - name: origin
    url: ORIGIN
policies:
  - name: public
    action: bypass
  - name: gate
    action: queue
    discipline: fifo
    capacity: 1
    admission_count: 100
    admission_window: 1s
    max_admitted: 1
    session_ttl: 30s
    admission_ttl: 30s
domains:
  - host: shop.example.com
    upstream: origin
    default_policy: public
    routes:
      - path: /buy
        match: exact
        policy: gate
`)
	first := call(gate, http.MethodGet, "shop.example.com", "/buy", "")
	if first.Code != http.StatusOK {
		t.Fatalf("first = %d %s", first.Code, first.Body.String())
	}
	waiting := call(gate, http.MethodGet, "shop.example.com", "/buy", "")
	if waiting.Code != http.StatusServiceUnavailable || errorCode(t, waiting) != "queued" || hits != 1 {
		t.Fatalf("waiting = %d hits=%d %s", waiting.Code, hits, waiting.Body.String())
	}
	full := call(gate, http.MethodGet, "shop.example.com", "/buy", "sf_admit=forged.token.value")
	if full.Code != http.StatusServiceUnavailable || errorCode(t, full) != "queue_full" || hits != 1 {
		t.Fatalf("forged = %d hits=%d %s", full.Code, hits, full.Body.String())
	}
}

func TestWebSocketAndStream(t *testing.T) {
	release := make(chan struct{})
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/socket" {
			hj, ok := w.(http.Hijacker)
			if !ok {
				http.Error(w, "no hijack", http.StatusInternalServerError)
				return
			}
			conn, buf, err := hj.Hijack()
			if err != nil {
				return
			}
			defer conn.Close()
			_, _ = buf.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
			_ = buf.Flush()
			got := make([]byte, 4)
			_, _ = io.ReadFull(conn, got)
			_, _ = conn.Write([]byte("pong"))
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("A"))
		w.(http.Flusher).Flush()
		<-release
		_, _ = w.Write([]byte("B"))
	}))
	t.Cleanup(origin.Close)
	gate := newGate(t, origin.URL, `
version: 1
allow_loopback_upstreams: true
dial_timeout: 1s
response_header_timeout: 2s
request_timeout: 5s
upstreams:
  - name: origin
    url: ORIGIN
policies:
  - name: public
    action: bypass
domains:
  - host: shop.example.com
    upstream: origin
    default_policy: public
    routes:
      - path: /stream
        match: exact
        policy: public
        stream: true
      - path: /socket
        match: exact
        policy: public
`)
	front := httptest.NewServer(middleware.Wrap(slog.New(slog.NewTextHandler(io.Discard, nil)), gate))
	t.Cleanup(front.Close)

	req, err := http.NewRequest(http.MethodGet, front.URL+"/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "shop.example.com"
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	got := make([]byte, 1)
	done := make(chan error, 1)
	go func() {
		_, err := io.ReadFull(res.Body, got)
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil || string(got) != "A" {
			t.Fatalf("first byte = %q err=%v", got, err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("stream was buffered")
	}
	close(release)
	rest, err := io.ReadAll(res.Body)
	if err != nil || string(rest) != "B" {
		t.Fatalf("rest = %q err=%v", rest, err)
	}

	conn, err := net.Dial("tcp", front.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, _ = io.WriteString(conn, "GET /socket HTTP/1.1\r\nHost: shop.example.com\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n\r\n")
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	reader := bufio.NewReader(conn)
	status, err := reader.ReadString('\n')
	if err != nil || !strings.Contains(status, "101") {
		t.Fatalf("status = %q err=%v", status, err)
	}
	for {
		line, err := reader.ReadString('\n')
		if err != nil || line == "\r\n" {
			break
		}
	}
	_, _ = conn.Write([]byte("ping"))
	reply := make([]byte, 4)
	_, _ = io.ReadFull(reader, reply)
	if string(reply) != "pong" {
		t.Fatalf("websocket reply = %q", reply)
	}
}

type recorded struct {
	Path, Host, XFF, Cookie, From string
}

func newGate(t *testing.T, originURL, body string) *Proxy {
	t.Helper()
	gate, _, _ := newStack(t, originURL, body)
	return gate
}

func newGateEngine(t *testing.T, originURL, body string) (*Proxy, *queue.Engine) {
	t.Helper()
	gate, eng, _ := newStack(t, originURL, body)
	return gate, eng
}

func newStack(t *testing.T, originURL, body string) (*Proxy, *queue.Engine, *miniredis.Miniredis) {
	t.Helper()
	doc := body
	if strings.Contains(body, "version:") {
		doc = strings.ReplaceAll(body, "ORIGIN", originURL)
	} else {
		doc = baseDocument(originURL, body)
	}
	return mustStack(t, doc)
}

func mustStack(t *testing.T, doc string) (*Proxy, *queue.Engine, *miniredis.Miniredis) {
	t.Helper()
	srv := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: srv.Addr(), MaxRetries: -1})
	t.Cleanup(func() { _ = client.Close() })
	cfg, err := Parse([]byte(doc), config.EnvDevelopment, true)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := admission.ParseKeys("test:" + base64.StdEncoding.EncodeToString(bytesRepeat()))
	if err != nil {
		t.Fatal(err)
	}
	eng := queue.New(client)
	gate, err := New(cfg, eng, client, keys, slog.New(slog.NewTextHandler(io.Discard, nil)), config.EnvDevelopment, nil)
	if err != nil {
		t.Fatal(err)
	}
	gate.Prime(context.Background())
	return gate, eng, srv
}

func baseDocument(originURL, policies string) string {
	name := policyName(policies)
	public := "  - name: public\n    action: bypass\n"
	if name == "public" {
		public = ""
	}
	return "version: 1\nallow_loopback_upstreams: true\ntrusted_proxies: [\"10.0.0.0/8\"]\ndial_timeout: 1s\nresponse_header_timeout: 2s\nrequest_timeout: 5s\nupstreams:\n  - name: origin\n    url: " + originURL + "\n    request_headers:\n      set:\n        X-From: surgefront\n    response_headers:\n      remove: [X-Origin-Internal]\npolicies:\n" + public + policies + "domains:\n  - host: shop.example.com\n    upstream: origin\n    default_policy: public\n    routes:\n      - path: /" + name + "\n        match: exact\n        policy: " + name + "\n"
}

func queuePolicy(name, replay string, max int) string {
	return "  - name: " + name + "\n    action: queue\n    replay: " + replay + "\n    discipline: fifo\n    capacity: 10\n    admission_count: 100\n    admission_window: 1s\n    max_admitted: " + itoa(max) + "\n    session_ttl: 30s\n    admission_ttl: 30s\n    token_ttl: 30s\n"
}

func policyName(policies string) string {
	_, rest, ok := strings.Cut(policies, "name: ")
	if !ok {
		return "public"
	}
	name, _, _ := strings.Cut(rest, "\n")
	return strings.TrimSpace(name)
}

func bytesRepeat() []byte {
	return []byte{
		9, 9, 9, 9, 9, 9, 9, 9,
		9, 9, 9, 9, 9, 9, 9, 9,
		9, 9, 9, 9, 9, 9, 9, 9,
		9, 9, 9, 9, 9, 9, 9, 9,
	}
}

func itoa(n int) string {
	if n == 1 {
		return "1"
	}
	if n == 5 {
		return "5"
	}
	return "10"
}

func call(gate *Proxy, method, host, path, cookies string) *httptest.ResponseRecorder {
	return callWith(gate, method, host, path, cookies, "203.0.113.8:4000", nil)
}

func callWith(gate *Proxy, method, host, path, cookies, remote string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "http://"+host+path, nil)
	req.Host = host
	req.RemoteAddr = remote
	if cookies != "" {
		req.Header.Set("Cookie", cookies)
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	rec := httptest.NewRecorder()
	gate.ServeHTTP(rec, req)
	return rec
}

func errorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body.Error.Code
}

func cookieHeader(rec *httptest.ResponseRecorder) string {
	var parts []string
	for _, c := range rec.Result().Cookies() {
		parts = append(parts, c.Name+"="+c.Value)
	}
	return strings.Join(parts, "; ")
}

func cookieValue(rec *httptest.ResponseRecorder, name string) string {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c.Value
		}
	}
	return ""
}
