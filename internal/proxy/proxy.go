package proxy

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"github.com/zaheercena/surgefront/internal/admission"
	"github.com/zaheercena/surgefront/internal/config"
	"github.com/zaheercena/surgefront/internal/httpx"
	"github.com/zaheercena/surgefront/internal/logging"
	"github.com/zaheercena/surgefront/internal/observability"
	"github.com/zaheercena/surgefront/internal/queue"
)

const (
	sessionCookie = "sf_session"
	admitCookie   = "sf_admit"
)

type hop struct {
	host  string
	proto string
	xff   string
}

type hopKey struct{}

// Proxy is the reverse proxy and admission gate.
type Proxy struct {
	cfg    *Config
	engine *queue.Engine
	redis  *goredis.Client
	keys   admission.Keys
	logger *slog.Logger
	env    config.Env
	origin map[string]*origin
	done   chan struct{}
	mu     sync.Mutex
}

type origin struct {
	cfg       *Upstream
	handler   *httputil.ReverseProxy
	transport *http.Transport
	healthy   atomic.Bool
}

// New builds upstream transports and configures queue policies.
// lookup may be nil. It exists so tests can force a DNS answer.
func New(cfg *Config, eng *queue.Engine, rdb *goredis.Client, keys admission.Keys, logger *slog.Logger, env config.Env, lookup lookupFunc) (*Proxy, error) {
	if cfg == nil || eng == nil || rdb == nil {
		return nil, errors.New("proxy is missing a dependency")
	}
	needsKey := false
	loadCtx, loadCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer loadCancel()
	for _, policy := range cfg.Policies {
		if policy.Action != actionQueue {
			continue
		}
		needsKey = true
		stored, ok, err := storedAdmissionLimit(loadCtx, rdb, policy.Name)
		if err != nil {
			return nil, err
		}
		if ok {
			policy.Queue.MaxAdmitted = stored
			if err := policy.Queue.Validate(); err != nil {
				return nil, err
			}
		}
		if err := eng.Configure(loadCtx, policy.Queue); err != nil {
			return nil, err
		}
	}
	if needsKey && !keys.CanSign() {
		return nil, errors.New("a queue policy requires SURGEFRONT_TOKEN_KEYS")
	}
	p := &Proxy{
		cfg:    cfg,
		engine: eng,
		redis:  rdb,
		keys:   keys,
		logger: logger,
		env:    env,
		origin: map[string]*origin{},
		done:   make(chan struct{}),
	}
	for name, up := range cfg.Upstreams {
		o := newOrigin(up, cfg, lookup)
		name := name
		o.handler.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
			if r.Context().Err() == nil {
				observability.UpstreamError()
				if p.logger != nil {
					p.logger.Warn("upstream request failed", "upstream", name, "error", logging.Redact(err.Error()))
				}
			}
			proxyError(w, r, err)
		}
		p.origin[name] = o
	}
	return p, nil
}

func newOrigin(up *Upstream, cfg *Config, lookup lookupFunc) *origin {
	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           newDialer(cfg.AllowLoopback, cfg.DialTimeout, lookup),
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   10,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   5 * time.Second,
		ExpectContinueTimeout: time.Second,
		ResponseHeaderTimeout: cfg.ResponseHeaderTimeout,
		TLSClientConfig: &tls.Config{
			MinVersion:         tls.VersionTLS12,
			ServerName:         up.URL.Hostname(),
			InsecureSkipVerify: up.InsecureTLS,
		},
	}
	o := &origin{cfg: up, transport: transport}
	o.healthy.Store(up.HealthPath == "")
	o.handler = &httputil.ReverseProxy{
		Rewrite:        rewrite(up),
		Transport:      transport,
		FlushInterval:  50 * time.Millisecond,
		ErrorHandler:   proxyError,
		ModifyResponse: modify(up),
	}
	return o
}

func rewrite(up *Upstream) func(*httputil.ProxyRequest) {
	return func(pr *httputil.ProxyRequest) {
		pr.SetURL(up.URL)
		pr.Out.Host = up.URL.Host
		for _, name := range up.RequestRemove {
			pr.Out.Header.Del(name)
		}
		for name, values := range up.RequestSet {
			pr.Out.Header.Del(name)
			for _, value := range values {
				pr.Out.Header.Add(name, value)
			}
		}
		stripCookies(pr.Out.Header)
		info, _ := pr.In.Context().Value(hopKey{}).(hop)
		if info.xff != "" {
			pr.Out.Header.Set("X-Forwarded-For", info.xff)
		}
		if info.host != "" {
			pr.Out.Header.Set("X-Forwarded-Host", info.host)
		}
		if info.proto != "" {
			pr.Out.Header.Set("X-Forwarded-Proto", info.proto)
		}
	}
}

func modify(up *Upstream) func(*http.Response) error {
	return func(res *http.Response) error {
		for _, name := range up.ResponseRemove {
			res.Header.Del(name)
		}
		for name, values := range up.ResponseSet {
			res.Header.Del(name)
			for _, value := range values {
				res.Header.Add(name, value)
			}
		}
		return nil
	}
}

func proxyError(w http.ResponseWriter, r *http.Request, err error) {
	if r.Context().Err() != nil {
		return
	}
	securityHeaders(w)
	httpx.WriteError(w, http.StatusBadGateway, "bad_gateway", "upstream request failed")
}

// Prime runs one health check before traffic is served.
// An upstream with no health path stays available.
func (p *Proxy) Prime(ctx context.Context) {
	for _, origin := range p.origin {
		if origin.cfg.HealthPath == "" {
			origin.healthy.Store(true)
			continue
		}
		p.probe(ctx, origin)
	}
}

// Run probes upstreams and admits waiting sessions until ctx is canceled.
func (p *Proxy) Run(ctx context.Context) {
	defer close(p.done)
	var wg sync.WaitGroup
	for _, origin := range p.origin {
		if origin.cfg.HealthPath == "" {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			p.probeLoop(ctx, origin)
		}()
	}
	for _, policy := range p.cfg.Policies {
		if policy.Action != actionQueue {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			p.admitLoop(ctx, policy)
		}()
	}
	wg.Wait()
}

// Done is closed after Run returns.
func (p *Proxy) Done() <-chan struct{} { return p.done }

func (p *Proxy) probeLoop(ctx context.Context, origin *origin) {
	p.probe(ctx, origin)
	ticker := time.NewTicker(origin.cfg.HealthInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			p.probe(ctx, origin)
		}
	}
}

func (p *Proxy) probe(ctx context.Context, origin *origin) {
	checkCtx, cancel := context.WithTimeout(ctx, origin.cfg.HealthInterval)
	defer cancel()
	req, err := http.NewRequestWithContext(checkCtx, http.MethodGet, origin.cfg.URL.String()+origin.cfg.HealthPath, nil)
	if err != nil {
		origin.healthy.Store(false)
		return
	}
	client := &http.Client{Transport: origin.transport, CheckRedirect: refuseRedirect}
	res, err := client.Do(req)
	if err != nil {
		origin.healthy.Store(false)
		p.warn("upstream health check failed", "upstream", origin.cfg.Name, "error", err)
		return
	}
	res.Body.Close()
	ok := res.StatusCode >= 200 && res.StatusCode < 300
	origin.healthy.Store(ok)
	if !ok {
		p.warn("upstream health check failed", "upstream", origin.cfg.Name, "status", res.StatusCode)
	}
}

func refuseRedirect(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

func (p *Proxy) admitLoop(ctx context.Context, policy *Policy) {
	interval := policy.Queue.AdmissionWindow / time.Duration(policy.Queue.AdmissionCount)
	if interval < 20*time.Millisecond {
		interval = 20 * time.Millisecond
	}
	batch := int(float64(policy.Queue.AdmissionCount) * float64(interval) / float64(policy.Queue.AdmissionWindow))
	if batch < 1 {
		batch = 1
	}
	if batch > 1000 {
		batch = 1000
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !policy.active(time.Now()) {
				continue
			}
			if _, err := p.engine.Admit(ctx, policy.Name, batch); err != nil && ctx.Err() == nil {
				p.warn("queue admission failed", "policy", policy.Name, "error", err)
			}
		}
	}
}

// ServeHTTP enforces the matched policy and, when allowed, proxies to the origin.
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	defer func() { observability.ProxyDuration(time.Since(start).Seconds()) }()
	w.Header().Del("Cache-Control")
	w.Header().Del("X-Frame-Options")
	w.Header().Del("Referrer-Policy")
	w.Header().Del("X-Content-Type-Options")
	host := requestHost(r.Host)
	domain, ok := p.cfg.domain(host)
	if !ok || host == "" {
		observability.Request("unknown_host")
		securityHeaders(w)
		httpx.WriteError(w, http.StatusMisdirectedRequest, "unknown_host", "unknown host")
		return
	}
	path, err := canonicalize(r.URL.Path)
	if err != nil {
		observability.Request("rejected")
		securityHeaders(w)
		httpx.WriteError(w, http.StatusBadRequest, "bad_path", "invalid path")
		return
	}
	if isRoomPath(path) {
		observability.Request("room")
		p.serveRoom(w, r, domain, host, path)
		return
	}
	selected, ok := choose(domain, p.cfg.Policies, path, r.Method, func(policy *Policy) bool {
		return policy.active(time.Now())
	})
	if !ok {
		observability.Request("no_route")
		securityHeaders(w)
		httpx.WriteError(w, http.StatusForbidden, "no_route", "no route")
		return
	}
	origin := p.origin[domain.Upstream]
	if origin == nil || !origin.healthy.Load() {
		observability.Request("error")
		securityHeaders(w)
		httpx.WriteError(w, http.StatusServiceUnavailable, "upstream_unavailable", "upstream unavailable")
		return
	}
	switch selected.policy.Action {
	case actionReject:
		observability.Request("rejected")
		securityHeaders(w)
		httpx.WriteError(w, http.StatusForbidden, "rejected", "request rejected")
	case actionBypass:
		observability.Request("bypass")
		p.forward(w, r, origin, selected.stream || websocket(r), host)
	default:
		p.queue(w, r, origin, selected, host, path)
	}
}

func (p *Proxy) queue(w http.ResponseWriter, r *http.Request, origin *origin, selected decision, host, path string) {
	policy := selected.policy
	secure := p.secureCookie(r)
	stream := selected.stream || websocket(r)
	allow, token, err := p.presented(r, policy, selected, host)
	if errors.Is(err, admission.ErrReplayed) {
		observability.Request("rejected")
		securityHeaders(w)
		httpx.WriteError(w, http.StatusForbidden, "replayed", "admission token was already used")
		return
	}
	if err != nil {
		if !p.failOpen(w, r, origin, policy, stream, host, err) {
			p.queueError(w, policy, sessionID(r), selected.pattern, secure, err)
		}
		return
	}
	if allow {
		observability.Request("admitted")
		p.setCookie(w, admitCookie, token, selected.pattern, policy.TokenTTL, secure)
		p.forward(w, r, origin, stream, host)
		return
	}
	sid := sessionID(r)
	if sid == "" {
		sid, err = queue.NewSessionID()
		if err != nil {
			observability.Request("error")
			p.fail(policy, "session")
			securityHeaders(w)
			httpx.WriteError(w, http.StatusServiceUnavailable, "unavailable", "admission unavailable")
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	sess, err := p.engine.Join(ctx, policy.Name, sid, policy.Priority)
	if errors.Is(err, queue.ErrInactive) {
		sid, err = queue.NewSessionID()
		if err == nil {
			sess, err = p.engine.Join(ctx, policy.Name, sid, policy.Priority)
		}
	}
	if err != nil {
		if p.failOpen(w, r, origin, policy, stream, host, err) {
			return
		}
		p.queueError(w, policy, sid, selected.pattern, secure, err)
		return
	}
	p.setCookie(w, sessionCookie, sid, "/", policy.Queue.SessionTTL, secure)
	if sess.State != queue.StateAdmitted {
		if _, admitErr := p.engine.Admit(ctx, policy.Name, 1); admitErr != nil && !errors.Is(admitErr, queue.ErrClosed) && !errors.Is(admitErr, queue.ErrExpired) {
			if p.failOpen(w, r, origin, policy, stream, host, admitErr) {
				return
			}
			p.queueError(w, policy, sid, selected.pattern, secure, admitErr)
			return
		}
		sess, err = p.engine.Status(ctx, policy.Name, sid)
		if err != nil {
			if p.failOpen(w, r, origin, policy, stream, host, err) {
				return
			}
			p.queueError(w, policy, sid, selected.pattern, secure, err)
			return
		}
	}
	if sess.State != queue.StateAdmitted {
		observability.Request("queued")
		if wantsHTML(r) && !stream {
			p.enterRoom(w, r, sid, path, policy.Queue.SessionTTL, secure)
			return
		}
		p.hold(w, r, sess)
		return
	}
	issued, jti, err := p.issue(policy, selected, host, sid)
	if err != nil {
		observability.Request("error")
		p.fail(policy, "token")
		securityHeaders(w)
		httpx.WriteError(w, http.StatusServiceUnavailable, "unavailable", "admission unavailable")
		return
	}
	if policy.Replay == replayOnce {
		if err := admission.UseOnce(ctx, p.redis, jti, policy.TokenTTL); err != nil {
			if p.failOpen(w, r, origin, policy, stream, host, err) {
				return
			}
			p.queueError(w, policy, sid, selected.pattern, secure, err)
			return
		}
	}
	observability.Request("admitted")
	p.setCookie(w, admitCookie, issued, selected.pattern, policy.TokenTTL, secure)
	p.forward(w, r, origin, stream, host)
}

func (p *Proxy) presented(r *http.Request, policy *Policy, selected decision, host string) (bool, string, error) {
	raw, err := r.Cookie(admitCookie)
	if err != nil || raw.Value == "" {
		return false, "", nil
	}
	claims, err := p.keys.Verify(raw.Value, time.Now())
	if err != nil {
		observability.Validation("invalid")
		return false, "", nil
	}
	if claims.Host != host || claims.Queue != policy.Name || claims.Route != selected.pattern || claims.Match != selected.match {
		observability.Validation("invalid")
		return false, "", nil
	}
	sid, err := r.Cookie(sessionCookie)
	if err != nil || sid.Value != claims.Session {
		return false, "", nil
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	sess, err := p.engine.Status(ctx, policy.Name, claims.Session)
	if err != nil {
		return false, "", err
	}
	if sess.State != queue.StateAdmitted {
		observability.Validation("revoked")
		return false, "", nil
	}
	if policy.Replay == replayOnce {
		ttl := time.Until(time.Unix(claims.Expires, 0))
		if err := admission.UseOnce(ctx, p.redis, claims.ID, ttl); err != nil {
			if errors.Is(err, admission.ErrReplayed) {
				observability.Validation("replayed")
			}
			return false, "", err
		}
	}
	observability.Validation("valid")
	return true, raw.Value, nil
}

func (p *Proxy) issue(policy *Policy, selected decision, host, sid string) (string, string, error) {
	campaign := policy.Campaign
	if campaign == "" {
		campaign = policy.Name
	}
	jti, err := queue.NewSessionID()
	if err != nil {
		return "", "", err
	}
	token, err := p.keys.Sign(admission.Claims{
		ID:       jti,
		Session:  sid,
		Queue:    policy.Name,
		Host:     host,
		Route:    selected.pattern,
		Match:    selected.match,
		Campaign: campaign,
	}, time.Now(), policy.TokenTTL)
	if err != nil {
		return "", "", err
	}
	return token, jti, nil
}

func (p *Proxy) forward(w http.ResponseWriter, r *http.Request, origin *origin, stream bool, host string) {
	trusted := p.cfg.trustedPeer(r.RemoteAddr)
	proto := externalProto(r, trusted)
	ctx := r.Context()
	if !stream {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, p.cfg.RequestTimeout)
		defer cancel()
		deadline := time.Now().Add(p.cfg.RequestTimeout)
		_ = http.NewResponseController(w).SetWriteDeadline(deadline)
		_ = http.NewResponseController(w).SetReadDeadline(deadline)
	} else {
		_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
		_ = http.NewResponseController(w).SetReadDeadline(time.Time{})
	}
	ctx = context.WithValue(ctx, hopKey{}, hop{host: host, proto: proto, xff: forwardedFor(r, trusted)})
	origin.handler.ServeHTTP(w, r.WithContext(ctx))
}

func (p *Proxy) failOpen(w http.ResponseWriter, r *http.Request, origin *origin, policy *Policy, stream bool, host string, err error) bool {
	if policy.OnError != errorOpen || !dependencyFailure(err) {
		return false
	}
	observability.Request("fail_open")
	p.warn("queue failed open", "policy", policy.Name, "error", logging.Redact(err.Error()))
	p.forward(w, r, origin, stream, host)
	return true
}

func dependencyFailure(err error) bool {
	return err != nil &&
		!errors.Is(err, queue.ErrFull) &&
		!errors.Is(err, queue.ErrInvalid) &&
		!errors.Is(err, admission.ErrReplayed) &&
		!errors.Is(err, admission.ErrToken)
}

func (p *Proxy) queueError(w http.ResponseWriter, policy *Policy, sid, pattern string, secure bool, err error) {
	if sid != "" {
		p.setCookie(w, sessionCookie, sid, pattern, policy.Queue.SessionTTL, secure)
	}
	switch {
	case errors.Is(err, queue.ErrFull):
		observability.Request("rejected")
		securityHeaders(w)
		httpx.WriteError(w, http.StatusServiceUnavailable, "queue_full", "queue is full")
	case errors.Is(err, admission.ErrReplayed):
		observability.Request("rejected")
		securityHeaders(w)
		httpx.WriteError(w, http.StatusForbidden, "replayed", "admission token was already used")
	default:
		observability.Request("error")
		p.warn("queue request failed", "policy", policy.Name, "error", logging.Redact(err.Error()))
		securityHeaders(w)
		httpx.WriteError(w, http.StatusServiceUnavailable, "unavailable", "admission unavailable")
	}
}

func (p *Proxy) fail(policy *Policy, why string) {
	p.warn("admission failed", "policy", policy.Name, "reason", why)
}

func (p *Proxy) hold(w http.ResponseWriter, r *http.Request, sess queue.Session) {
	securityHeaders(w)
	w.Header().Set("Retry-After", "2")
	body := map[string]any{
		"error": map[string]string{"code": "queued", "message": "waiting for admission"},
		"queue": queueView(sess),
	}
	httpx.WriteJSON(w, http.StatusServiceUnavailable, body)
}

func queueView(sess queue.Session) map[string]any {
	view := map[string]any{
		"state":          string(sess.State),
		"position":       sess.Position,
		"waiting_ahead":  sess.WaitingAhead,
		"estimate_known": sess.EstimateKnown,
	}
	if sess.EstimateKnown {
		view["estimated_wait_ms"] = sess.EstimatedWait.Milliseconds()
	}
	return view
}

func (p *Proxy) setCookie(w http.ResponseWriter, name, value, path string, ttl time.Duration, secure bool) {
	if path == "" {
		path = "/"
	}
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     path,
		MaxAge:   int(ttl.Seconds()),
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

func (p *Proxy) secureCookie(r *http.Request) bool {
	if p.env == config.EnvProduction {
		return true
	}
	return externalProto(r, p.cfg.trustedPeer(r.RemoteAddr)) == "https"
}

func (p *Proxy) warn(msg string, args ...any) {
	if p.logger != nil {
		p.logger.Warn(msg, args...)
	}
}

func (c *Config) trustedPeer(remote string) bool {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	for _, network := range c.Trusted {
		if network.Contains(ip) {
			return true
		}
	}
	return false
}

func requestHost(host string) string {
	name, _, err := net.SplitHostPort(host)
	if err != nil {
		name = host
	}
	name = strings.ToLower(strings.TrimSpace(name))
	if strings.ContainsAny(name, " /\\@") || name == "" {
		return ""
	}
	return name
}

func externalProto(r *http.Request, trusted bool) string {
	if r.TLS != nil {
		return "https"
	}
	if trusted {
		switch strings.ToLower(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto"))) {
		case "https":
			return "https"
		case "http":
			return "http"
		}
	}
	return "http"
}

func forwardedFor(r *http.Request, trusted bool) string {
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		peer = r.RemoteAddr
	}
	if !trusted {
		return peer
	}
	prior := r.Header.Get("X-Forwarded-For")
	if prior == "" || len(prior) > 512 || strings.ContainsAny(prior, "\r\n") {
		return peer
	}
	return prior + ", " + peer
}

func sessionID(r *http.Request) string {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return ""
	}
	id := c.Value
	if len(id) < 16 || len(id) > 64 {
		return ""
	}
	for i := 0; i < len(id); i++ {
		ch := id[i]
		switch {
		case ch >= 'a' && ch <= 'z', ch >= 'A' && ch <= 'Z', ch >= '0' && ch <= '9', ch == '_', ch == '-':
		default:
			return ""
		}
	}
	return id
}

func websocket(r *http.Request) bool {
	return strings.EqualFold(r.Header.Get("Upgrade"), "websocket") && strings.Contains(strings.ToLower(r.Header.Get("Connection")), "upgrade")
}

func wantsHTML(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}

func stripCookies(h http.Header) {
	lines := h.Values("Cookie")
	if len(lines) == 0 {
		return
	}
	h.Del("Cookie")
	for _, line := range lines {
		var kept []string
		for _, part := range strings.Split(line, ";") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			name, _, _ := strings.Cut(part, "=")
			if name == sessionCookie || name == admitCookie {
				continue
			}
			kept = append(kept, part)
		}
		if len(kept) > 0 {
			h.Add("Cookie", strings.Join(kept, "; "))
		}
	}
}

func securityHeaders(w http.ResponseWriter) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
}
