package proxy

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/zaheercena/surgefront/internal/config"
)

func TestParseRejectsDangerousUpstreams(t *testing.T) {
	raw := []byte(`
version: 1
upstreams:
  - name: origin
    url: http://169.254.169.254
policies:
  - name: public
    action: bypass
domains:
  - host: shop.example.com
    upstream: origin
    default_policy: public
`)
	if _, err := Parse(raw, config.EnvProduction, false); err == nil {
		t.Fatal("metadata address was accepted")
	}
	raw = []byte(`
version: 1
allow_loopback_upstreams: true
upstreams:
  - name: origin
    url: http://127.0.0.1:8080
policies:
  - name: public
    action: bypass
domains:
  - host: shop.example.com
    upstream: origin
    default_policy: public
`)
	if _, err := Parse(raw, config.EnvProduction, false); err == nil {
		t.Fatal("production accepted loopback")
	}
	if _, err := Parse(raw, config.EnvDevelopment, false); err != nil {
		t.Fatal(err)
	}
}

func TestParseRejectsFailOpenInProduction(t *testing.T) {
	raw := []byte(`
version: 1
upstreams:
  - name: origin
    url: https://origin.example
policies:
  - name: gate
    action: queue
    on_error: open
    capacity: 10
    admission_count: 10
    admission_window: 1s
    max_admitted: 10
    session_ttl: 30s
    admission_ttl: 30s
domains:
  - host: shop.example.com
    upstream: origin
    default_policy: gate
`)
	if _, err := Parse(raw, config.EnvProduction, false); err == nil {
		t.Fatal("fail-open was accepted")
	}
	if _, err := Parse(raw, config.EnvProduction, true); err != nil {
		t.Fatal(err)
	}
}

func TestDialBlocksRebindingAndLoopback(t *testing.T) {
	blocked := newDialer(true, time.Second, func(context.Context, string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("203.0.113.10"), net.ParseIP("169.254.169.254")}, nil
	})
	_, err := blocked(context.Background(), "tcp", "origin.example:80")
	if !errors.Is(err, ErrUpstreamBlocked) {
		t.Fatalf("rebinding err = %v", err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	deny := newDialer(false, time.Second, nil)
	if _, err := deny(context.Background(), "tcp", ln.Addr().String()); !errors.Is(err, ErrUpstreamBlocked) {
		t.Fatalf("loopback err = %v", err)
	}
	allow := newDialer(true, time.Second, nil)
	conn, err := allow(context.Background(), "tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
}

func TestRoutePrecedence(t *testing.T) {
	cfg, err := Parse([]byte(`
version: 1
upstreams:
  - name: origin
    url: https://origin.example
policies:
  - name: public
    action: bypass
  - name: gate
    action: reject
  - name: later
    action: reject
    active_from: "2030-01-01T00:00:00Z"
domains:
  - host: shop.example.com
    upstream: origin
    default_policy: public
    routes:
      - path: /checkout
        match: prefix
        policy: gate
      - path: /checkout/now
        match: exact
        policy: later
      - path: /only-get
        methods: [GET]
        policy: gate
`), config.EnvProduction, false)
	if err != nil {
		t.Fatal(err)
	}
	domain := cfg.byHost["shop.example.com"]
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	active := func(p *Policy) bool { return p.active(now) }
	got, ok := choose(domain, cfg.Policies, "/checkout/cart", httpGET, active)
	if !ok || got.policy.Name != "gate" || got.pattern != "/checkout" {
		t.Fatalf("prefix = %+v ok=%v", got, ok)
	}
	got, ok = choose(domain, cfg.Policies, "/checkout/now", httpGET, active)
	if !ok || got.policy.Name != "gate" {
		t.Fatalf("inactive exact route should fall through to the prefix, got %+v", got.policy)
	}
	got, ok = choose(domain, cfg.Policies, "/only-get", "POST", active)
	if !ok || got.policy.Name != "public" || got.pattern != "/" {
		t.Fatalf("method miss = %+v", got)
	}
	if _, err := canonicalize("/checkout/../admin"); err == nil {
		t.Fatal("traversal was accepted")
	}
}

const httpGET = "GET"

func TestParseWaitingRoom(t *testing.T) {
	ok := []byte(`
version: 1
allow_loopback_upstreams: true
upstreams:
  - name: origin
    url: http://127.0.0.1:8080
policies:
  - name: public
    action: bypass
  - name: gate
    action: queue
    discipline: fifo
    capacity: 10
    admission_count: 1
    admission_window: 1s
    max_admitted: 1
    session_ttl: 30s
    admission_ttl: 30s
    waiting_message: The launch is open.
domains:
  - host: shop.example.com
    upstream: origin
    default_policy: public
    waiting_room:
      title: Launch line
      logo_url: https://cdn.example/logo.png
      primary_color: "#102033"
      secondary_color: "#F4F7FB"
      text_color: "#102033"
`)
	cfg, err := Parse(ok, config.EnvDevelopment, false)
	if err != nil {
		t.Fatal(err)
	}
	domain, found := cfg.domain("shop.example.com")
	if !found || domain.Brand.Title != "Launch line" || domain.Brand.LogoURL != "https://cdn.example/logo.png" {
		t.Fatalf("brand = %+v", domain.Brand)
	}
	if cfg.Policies["gate"].WaitingMessage != "The launch is open." {
		t.Fatal("waiting message was dropped")
	}
	reject := func(doc string) {
		t.Helper()
		if _, err := Parse([]byte(doc), config.EnvDevelopment, false); err == nil {
			t.Fatalf("accepted branding:\n%s", doc)
		}
	}
	reject(strings.Replace(string(ok), "https://cdn.example/logo.png", "javascript:alert(1)", 1))
	reject(strings.Replace(string(ok), "https://cdn.example/logo.png", "http://cdn.example/logo.png", 1))
	reject(strings.Replace(string(ok), `primary_color: "#102033"
      secondary_color: "#F4F7FB"
      text_color: "#102033"`, `primary_color: "#FFFFFF"
      secondary_color: "#FFFFFF"
      text_color: "#000000"`, 1))
	reject(strings.Replace(string(ok), "title: Launch line", "title: \""+strings.Repeat("a", 81)+"\"", 1))
	reject(strings.Replace(string(ok), "action: bypass", "action: bypass\n    waiting_message: no", 1))
}
