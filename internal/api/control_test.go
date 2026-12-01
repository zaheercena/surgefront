package api_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/jackc/pgx/v5/pgxpool"
	goredis "github.com/redis/go-redis/v9"

	"github.com/zaheercena/surgefront/internal/admission"
	"github.com/zaheercena/surgefront/internal/api"
	"github.com/zaheercena/surgefront/internal/control"
	"github.com/zaheercena/surgefront/internal/migrate"
	"github.com/zaheercena/surgefront/internal/testutil"
	"github.com/zaheercena/surgefront/migrations"
)

func TestMain(m *testing.M) {
	url, stop, err := testutil.StartPostgres()
	if err != nil {
		io.WriteString(os.Stderr, err.Error()+"\n")
		os.Exit(1)
	}
	testDatabaseURL = url
	code := m.Run()
	if err := stop(); err != nil && code == 0 {
		code = 1
	}
	os.Exit(code)
}

var testDatabaseURL string

func TestDispatchKeepsAPIOffTheProxy(t *testing.T) {
	apiHit := false
	proxyHit := false
	dashHit := false
	handler := api.Dispatch(
		http.HandlerFunc(func(http.ResponseWriter, *http.Request) { apiHit = true }),
		http.HandlerFunc(func(http.ResponseWriter, *http.Request) { proxyHit = true }),
		http.HandlerFunc(func(http.ResponseWriter, *http.Request) { dashHit = true }),
	)
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/v1/domains", nil))
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/checkout", nil))
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/dashboard", nil))
	rec := httptest.NewRecorder()
	api.Dispatch(nil, nil, nil).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/checkout", nil))
	if !apiHit || !proxyHit || !dashHit || rec.Code != http.StatusNotFound {
		t.Fatalf("api=%v proxy=%v dash=%v bare=%d", apiHit, proxyHit, dashHit, rec.Code)
	}
}

func TestControlAndAdmission(t *testing.T) {
	h := newHarness(t, 100)
	if rec := h.do(http.MethodGet, "/api/v1/policies", "", nil, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous = %d %s", rec.Code, rec.Body.String())
	}
	if rec := h.do(http.MethodPost, "/api/v1/upstreams", h.admit, map[string]any{"name": "origin", "url": "http://203.0.113.10"}, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("admission key write = %d %s", rec.Code, rec.Body.String())
	}
	if rec := h.do(http.MethodPost, "/api/v1/upstreams", h.admin, map[string]any{"name": "bad", "url": "http://169.254.169.254"}, ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("metadata upstream = %d %s", rec.Code, rec.Body.String())
	}
	up := h.create(t, "/api/v1/upstreams", map[string]any{"name": "origin", "url": "http://203.0.113.10"})
	pub := h.create(t, "/api/v1/policies", map[string]any{"name": "public", "action": "bypass"})
	deny := h.create(t, "/api/v1/policies", map[string]any{"name": "deny", "action": "reject"})
	gate := h.create(t, "/api/v1/policies", queueBody("gate", 1, 1, "session"))
	once := h.create(t, "/api/v1/policies", queueBody("once", 5, 10, "single_use"))
	sale := h.create(t, "/api/v1/policies", map[string]any{"name": "sale", "action": "bypass"})
	replay := h.do(http.MethodPost, "/api/v1/policies", h.admin, queueBody("other", 5, 10, "session"), "idem-key-1")
	again := h.do(http.MethodPost, "/api/v1/policies", h.admin, queueBody("other", 5, 10, "session"), "idem-key-1")
	if replay.Code != http.StatusCreated || again.Code != http.StatusCreated || jsonField(t, replay, "id") != jsonField(t, again, "id") {
		t.Fatalf("idempotency = %d %d %s %s", replay.Code, again.Code, replay.Body.String(), again.Body.String())
	}
	changed := h.do(http.MethodPost, "/api/v1/policies", h.admin, queueBody("changed", 5, 10, "session"), "idem-key-1")
	if changed.Code != http.StatusConflict {
		t.Fatalf("idempotency mismatch = %d %s", changed.Code, changed.Body.String())
	}

	domain := h.create(t, "/api/v1/domains", map[string]any{"host": h.host, "upstream_id": up, "default_policy_id": deny})
	h.create(t, "/api/v1/domains/"+domain+"/routes", map[string]any{"path": "/buy", "match": "exact", "policy_id": gate})
	h.create(t, "/api/v1/domains/"+domain+"/routes", map[string]any{"path": "/once", "match": "exact", "policy_id": once})
	vip := h.create(t, "/api/v1/domains/"+domain+"/routes", map[string]any{"path": "/vip", "match": "exact", "policy_id": deny})
	if rec := h.do(http.MethodPost, "/api/v1/domains/"+domain+"/routes", h.admin, map[string]any{"path": "/a/../admin", "policy_id": pub}, ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("traversal = %d %s", rec.Code, rec.Body.String())
	}
	if rec := h.do(http.MethodGet, "/api/v1/domains/"+domain, h.other, nil, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("cross tenant = %d %s", rec.Code, rec.Body.String())
	}

	open := h.do(http.MethodPost, "/api/v1/queue/join", h.admit, map[string]any{"host": h.host, "path": "/catalog", "method": "GET"}, "")
	if open.Code != http.StatusForbidden || errorCode(t, open) != "rejected" {
		t.Fatalf("default reject = %d %s", open.Code, open.Body.String())
	}
	first := h.do(http.MethodPost, "/api/v1/queue/join", h.admit, map[string]any{"host": h.host, "path": "/buy", "method": "GET"}, "")
	if first.Code != http.StatusOK || jsonField(t, first, "decision") != "admitted" || jsonField(t, first, "token") == "" {
		t.Fatalf("first = %d %s", first.Code, first.Body.String())
	}
	second := h.do(http.MethodPost, "/api/v1/queue/join", h.admit, map[string]any{"host": h.host, "path": "/buy", "method": "GET"}, "")
	if second.Code != http.StatusAccepted || jsonField(t, second, "decision") != "queued" {
		t.Fatalf("second = %d %s", second.Code, second.Body.String())
	}
	third := h.do(http.MethodPost, "/api/v1/queue/join", h.admit, map[string]any{"host": h.host, "path": "/buy", "method": "GET"}, "")
	if third.Code != http.StatusServiceUnavailable || errorCode(t, third) != "queue_full" {
		t.Fatalf("full = %d %s", third.Code, third.Body.String())
	}
	valid := h.do(http.MethodPost, "/api/v1/admission/validate", h.admit, map[string]any{"token": jsonField(t, first, "token")}, "")
	if valid.Code != http.StatusOK || jsonField(t, valid, "decision") != "admitted" {
		t.Fatalf("validate = %d %s", valid.Code, valid.Body.String())
	}
	left := h.do(http.MethodPost, "/api/v1/queue/leave", h.admit, map[string]any{"policy_id": gate, "session_id": jsonField(t, first, "session_id")}, "")
	if left.Code != http.StatusOK {
		t.Fatalf("leave = %d %s", left.Code, left.Body.String())
	}
	revoked := h.do(http.MethodPost, "/api/v1/admission/validate", h.admit, map[string]any{"token": jsonField(t, first, "token")}, "")
	if revoked.Code != http.StatusOK || jsonField(t, revoked, "decision") != "revoked" {
		t.Fatalf("revoked = %d %s", revoked.Code, revoked.Body.String())
	}

	one := h.do(http.MethodPost, "/api/v1/queue/join", h.admit, map[string]any{"host": h.host, "path": "/once", "method": "GET"}, "")
	if one.Code != http.StatusOK {
		t.Fatalf("single use join = %d %s", one.Code, one.Body.String())
	}
	if rec := h.do(http.MethodPost, "/api/v1/admission/validate", h.admit, map[string]any{"token": jsonField(t, one, "token")}, ""); rec.Code != http.StatusOK {
		t.Fatalf("single use validate = %d %s", rec.Code, rec.Body.String())
	}
	if rec := h.do(http.MethodPost, "/api/v1/admission/validate", h.admit, map[string]any{"token": jsonField(t, one, "token")}, ""); rec.Code != http.StatusForbidden || errorCode(t, rec) != "replayed" {
		t.Fatalf("replay = %d %s", rec.Code, rec.Body.String())
	}

	if rec := h.do(http.MethodPost, "/api/v1/queue/join", h.admit, map[string]any{"host": h.host, "path": "/vip", "method": "GET"}, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("vip before campaign = %d %s", rec.Code, rec.Body.String())
	}
	campaign := h.create(t, "/api/v1/campaigns", map[string]any{"name": "launch"})
	h.create(t, "/api/v1/campaigns/"+campaign+"/policies", map[string]any{"policy_id": sale, "domain_id": domain, "route_id": vip})
	if rec := h.do(http.MethodPost, "/api/v1/campaigns/"+campaign+"/activate", h.admin, nil, ""); rec.Code != http.StatusOK {
		t.Fatalf("activate = %d %s", rec.Code, rec.Body.String())
	}
	if rec := h.do(http.MethodPost, "/api/v1/queue/join", h.admit, map[string]any{"host": h.host, "path": "/vip", "method": "GET"}, ""); rec.Code != http.StatusOK || jsonField(t, rec, "decision") != "bypass" {
		t.Fatalf("vip campaign = %d %s", rec.Code, rec.Body.String())
	}

	logs := h.do(http.MethodGet, "/api/v1/audit-logs?limit=100", h.admin, nil, "")
	if logs.Code != http.StatusOK || !strings.Contains(logs.Body.String(), "domain.create") || strings.Contains(logs.Body.String(), h.admin) {
		t.Fatalf("audit = %d %s", logs.Code, logs.Body.String())
	}
	spec := h.do(http.MethodGet, "/api/v1/openapi.yaml", "", nil, "")
	if spec.Code != http.StatusOK || !strings.Contains(spec.Body.String(), "/api/v1/queue/join") {
		t.Fatalf("openapi = %d %s", spec.Code, spec.Body.String())
	}
}

func TestRateLimitAndFailClosed(t *testing.T) {
	h := newHarness(t, 2)
	for i := 0; i < 2; i++ {
		if rec := h.do(http.MethodGet, "/api/v1/policies", h.admin, nil, ""); rec.Code != http.StatusOK {
			t.Fatalf("allowed = %d", rec.Code)
		}
	}
	limited := h.do(http.MethodGet, "/api/v1/policies", h.admin, nil, "")
	if limited.Code != http.StatusTooManyRequests || limited.Header().Get("Retry-After") == "" {
		t.Fatalf("limited = %d retry=%q", limited.Code, limited.Header().Get("Retry-After"))
	}

	closed := newHarness(t, 100)
	origin := closed.create(t, "/api/v1/upstreams", map[string]any{"name": "origin", "url": "http://203.0.113.10"})
	policy := closed.create(t, "/api/v1/policies", queueBody("gate", 5, 10, "session"))
	closed.create(t, "/api/v1/domains", map[string]any{"host": closed.host, "upstream_id": origin, "default_policy_id": policy})
	closed.srv.Close()
	rec := closed.do(http.MethodPost, "/api/v1/queue/join", closed.admit, map[string]any{"host": closed.host, "path": "/", "method": "GET"}, "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("redis down = %d %s", rec.Code, rec.Body.String())
	}
}

type harness struct {
	handler http.Handler
	admin   string
	admit   string
	other   string
	host    string
	srv     *miniredis.Miniredis
}

func newHarness(t *testing.T, limit int) *harness {
	t.Helper()
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, testDatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := migrate.Apply(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), conn.Conn(), migrations.FS); err != nil {
		conn.Release()
		t.Fatal(err)
	}
	conn.Release()

	slug := fmt.Sprintf("org%x", time.Now().UnixNano())
	org, err := control.CreateOrganization(ctx, pool, slug, slug)
	if err != nil {
		t.Fatal(err)
	}
	_ = org
	admin, err := control.IssueAPIKey(ctx, pool, slug, "admin", []string{control.ScopeRead, control.ScopeWrite, control.ScopeAdmit, control.ScopeKeys})
	if err != nil {
		t.Fatal(err)
	}
	admit, err := control.IssueAPIKey(ctx, pool, slug, "admit", []string{control.ScopeAdmit})
	if err != nil {
		t.Fatal(err)
	}
	otherOrg := slug + "-b"
	if _, err := control.CreateOrganization(ctx, pool, otherOrg, otherOrg); err != nil {
		t.Fatal(err)
	}
	other, err := control.IssueAPIKey(ctx, pool, otherOrg, "admin", []string{control.ScopeRead, control.ScopeWrite})
	if err != nil {
		t.Fatal(err)
	}
	srv := miniredis.RunT(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: srv.Addr(), MaxRetries: -1})
	t.Cleanup(func() { _ = rdb.Close() })
	keys, err := admission.ParseKeys("test:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	svc := control.New(control.Options{Pool: pool, Redis: rdb, Keys: keys, AllowFailOpen: false, RateLimit: limit, RateWindow: time.Minute, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	return &harness{
		handler: api.NewServer(slog.New(slog.NewTextHandler(io.Discard, nil)), "test", time.Second, nil, svc),
		admin:   admin.Secret,
		admit:   admit.Secret,
		other:   other.Secret,
		host:    slug + ".example.com",
		srv:     srv,
	}
}

func (h *harness) create(t *testing.T, path string, body any) string {
	t.Helper()
	rec := h.do(http.MethodPost, path, h.admin, body, "")
	if rec.Code != http.StatusCreated && rec.Code != http.StatusOK {
		t.Fatalf("%s = %d %s", path, rec.Code, rec.Body.String())
	}
	return jsonField(t, rec, "id")
}

func (h *harness) do(method, path, token string, body any, idem string) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if idem != "" {
		req.Header.Set("Idempotency-Key", idem)
	}
	rec := httptest.NewRecorder()
	h.handler.ServeHTTP(rec, req)
	return rec
}

func queueBody(name string, maxAdmitted, capacity int, replay string) map[string]any {
	return map[string]any{
		"name": name, "action": "queue",
		"queue": map[string]any{
			"discipline": "fifo", "capacity": capacity, "admission_count": 100,
			"admission_window": "1s", "max_admitted": maxAdmitted,
			"session_ttl": "30s", "admission_ttl": "30s", "token_ttl": "30s",
			"replay": replay,
		},
	}
}

func jsonField(t *testing.T, rec *httptest.ResponseRecorder, field string) string {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	value, _ := body[field].(string)
	return value
}

func TestPrincipalMembersAndQueues(t *testing.T) {
	h := newHarness(t, 100)
	who := h.do(http.MethodGet, "/api/v1/principal", h.admin, nil, "")
	if who.Code != http.StatusOK || !strings.Contains(who.Body.String(), `"prefix"`) || strings.Contains(who.Body.String(), h.admin) {
		t.Fatalf("principal = %d %s", who.Code, who.Body.String())
	}
	if rec := h.do(http.MethodGet, "/api/v1/principal", h.admit, nil, ""); rec.Code != http.StatusOK {
		t.Fatalf("admit principal = %d %s", rec.Code, rec.Body.String())
	}
	id := h.create(t, "/api/v1/members", map[string]any{"email": "ada@example.com", "display_name": "Ada", "role": "operator"})
	again := h.do(http.MethodPost, "/api/v1/members", h.admin, map[string]any{"email": "ada@example.com", "display_name": "Ada", "role": "operator"}, "")
	if again.Code != http.StatusConflict {
		t.Fatalf("duplicate member = %d %s", again.Code, again.Body.String())
	}
	if rec := h.do(http.MethodPut, "/api/v1/members/"+id, h.other, map[string]any{"role": "viewer"}, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("cross tenant role = %d %s", rec.Code, rec.Body.String())
	}
	if rec := h.do(http.MethodPut, "/api/v1/members/"+id, h.admin, map[string]any{"role": "viewer"}, ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"viewer"`) {
		t.Fatalf("role = %d %s", rec.Code, rec.Body.String())
	}
	listed := h.do(http.MethodGet, "/api/v1/members", h.admin, nil, "")
	if listed.Code != http.StatusOK || !strings.Contains(listed.Body.String(), "ada@example.com") {
		t.Fatalf("members = %d %s", listed.Code, listed.Body.String())
	}
	if rec := h.do(http.MethodDelete, "/api/v1/members/"+id, h.admin, nil, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete member = %d %s", rec.Code, rec.Body.String())
	}
	h.create(t, "/api/v1/policies", queueBody("gate", 5, 10, "session"))
	queues := h.do(http.MethodGet, "/api/v1/queues", h.admin, nil, "")
	if queues.Code != http.StatusOK || !strings.Contains(queues.Body.String(), `"configured":false`) || strings.Contains(queues.Body.String(), "session") {
		t.Fatalf("queues = %d %s", queues.Code, queues.Body.String())
	}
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
