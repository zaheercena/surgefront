package proxy

import (
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/zaheercena/surgefront/internal/config"
	"github.com/zaheercena/surgefront/internal/queue"
)

const (
	actionBypass = "bypass"
	actionReject = "reject"
	actionQueue  = "queue"

	matchExact  = "exact"
	matchPrefix = "prefix"

	replaySession = "session"
	replayOnce    = "single_use"

	errorClosed = "closed"
	errorOpen   = "open"

	schemaVersion = 1
)

// Config is a validated proxy file.
type Config struct {
	Trusted               []*net.IPNet
	RequestTimeout        time.Duration
	ResponseHeaderTimeout time.Duration
	DialTimeout           time.Duration
	AllowLoopback         bool
	Upstreams             map[string]*Upstream
	Domains               []*Domain
	byHost                map[string]*Domain
	Policies              map[string]*Policy
}

// Upstream is one origin.
type Upstream struct {
	Name           string
	URL            *url.URL
	HealthPath     string
	HealthInterval time.Duration
	InsecureTLS    bool
	RequestSet     http.Header
	RequestRemove  []string
	ResponseSet    http.Header
	ResponseRemove []string
}

// Domain is one site and its routes.
type Domain struct {
	Host          string
	Upstream      string
	DefaultPolicy string
	Brand         Brand
	Routes        []Route
}

// Brand is the public waiting room appearance for one domain.
type Brand struct {
	Title     string
	Message   string
	LogoURL   string
	Primary   string
	Secondary string
	Text      string
}

// Route is a path rule. Methods empty means every method.
type Route struct {
	Path    string
	Match   string
	Methods map[string]struct{}
	Policy  string
	Stream  bool
	index   int
}

// Policy decides what happens after a route matches.
type Policy struct {
	Name           string
	Description    string
	Action         string
	Enabled        bool
	ActiveFrom     time.Time
	ActiveUntil    time.Time
	Queue          queue.Spec
	TokenTTL       time.Duration
	Priority       int
	OnError        string
	Replay         string
	Campaign       string
	WaitingMessage string
}

type file struct {
	Version               int            `yaml:"version"`
	TrustedProxies        []string       `yaml:"trusted_proxies"`
	RequestTimeout        string         `yaml:"request_timeout"`
	ResponseHeaderTimeout string         `yaml:"response_header_timeout"`
	DialTimeout           string         `yaml:"dial_timeout"`
	AllowLoopback         bool           `yaml:"allow_loopback_upstreams"`
	Upstreams             []upstreamFile `yaml:"upstreams"`
	Domains               []domainFile   `yaml:"domains"`
	Policies              []policyFile   `yaml:"policies"`
}

type upstreamFile struct {
	Name           string     `yaml:"name"`
	URL            string     `yaml:"url"`
	HealthPath     string     `yaml:"health_path"`
	HealthInterval string     `yaml:"health_interval"`
	InsecureTLS    bool       `yaml:"insecure_skip_verify"`
	Request        headerFile `yaml:"request_headers"`
	Response       headerFile `yaml:"response_headers"`
}

type headerFile struct {
	Set    map[string]string `yaml:"set"`
	Remove []string          `yaml:"remove"`
}

type domainFile struct {
	Host          string           `yaml:"host"`
	Upstream      string           `yaml:"upstream"`
	DefaultPolicy string           `yaml:"default_policy"`
	WaitingRoom   *waitingRoomFile `yaml:"waiting_room"`
	Routes        []routeFile      `yaml:"routes"`
}

type waitingRoomFile struct {
	Title     string `yaml:"title"`
	Message   string `yaml:"message"`
	LogoURL   string `yaml:"logo_url"`
	Primary   string `yaml:"primary_color"`
	Secondary string `yaml:"secondary_color"`
	Text      string `yaml:"text_color"`
}

type routeFile struct {
	Path    string   `yaml:"path"`
	Match   string   `yaml:"match"`
	Methods []string `yaml:"methods"`
	Policy  string   `yaml:"policy"`
	Stream  bool     `yaml:"stream"`
}

type policyFile struct {
	Name            string `yaml:"name"`
	Description     string `yaml:"description"`
	Action          string `yaml:"action"`
	Enabled         *bool  `yaml:"enabled"`
	ActiveFrom      string `yaml:"active_from"`
	ActiveUntil     string `yaml:"active_until"`
	Discipline      string `yaml:"discipline"`
	Capacity        int    `yaml:"capacity"`
	AdmissionCount  int    `yaml:"admission_count"`
	AdmissionWindow string `yaml:"admission_window"`
	MaxAdmitted     int    `yaml:"max_admitted"`
	SessionTTL      string `yaml:"session_ttl"`
	AdmissionTTL    string `yaml:"admission_ttl"`
	TokenTTL        string `yaml:"token_ttl"`
	MaxPriority     int    `yaml:"max_priority"`
	Priority        int    `yaml:"priority"`
	Overflow        string `yaml:"overflow"`
	OnError         string `yaml:"on_error"`
	Replay          string `yaml:"replay"`
	Campaign        string `yaml:"campaign"`
	WaitingMessage  string `yaml:"waiting_message"`
}

// Parse validates a versioned proxy file.
// allowFailOpen must be true before a policy may use on_error: open.
// Production rejects loopback upstreams and skipped TLS verification.
func Parse(raw []byte, env config.Env, allowFailOpen bool) (*Config, error) {
	dec := yaml.NewDecoder(strings.NewReader(string(raw)))
	dec.KnownFields(true)
	var in file
	if err := dec.Decode(&in); err != nil {
		return nil, fmt.Errorf("proxy config: %w", err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err == nil {
		return nil, errors.New("proxy config must contain one document")
	} else if !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("proxy config: %w", err)
	}
	if in.Version != schemaVersion {
		return nil, fmt.Errorf("proxy config version must be %d", schemaVersion)
	}
	cfg := &Config{
		RequestTimeout:        60 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		DialTimeout:           5 * time.Second,
		AllowLoopback:         in.AllowLoopback,
		Upstreams:             map[string]*Upstream{},
		byHost:                map[string]*Domain{},
		Policies:              map[string]*Policy{},
	}
	if env == config.EnvProduction && in.AllowLoopback {
		return nil, errors.New("allow_loopback_upstreams is rejected in production")
	}
	var errs []error
	if in.RequestTimeout != "" {
		cfg.RequestTimeout = parseDuration("request_timeout", in.RequestTimeout, time.Second, 5*time.Minute, &errs)
	}
	if in.ResponseHeaderTimeout != "" {
		cfg.ResponseHeaderTimeout = parseDuration("response_header_timeout", in.ResponseHeaderTimeout, time.Second, time.Minute, &errs)
	}
	if in.DialTimeout != "" {
		cfg.DialTimeout = parseDuration("dial_timeout", in.DialTimeout, 100*time.Millisecond, 30*time.Second, &errs)
	}
	for _, cidr := range in.TrustedProxies {
		n, err := parseNet(cidr)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		cfg.Trusted = append(cfg.Trusted, n)
	}
	if len(in.Upstreams) == 0 || len(in.Domains) == 0 || len(in.Policies) == 0 {
		errs = append(errs, errors.New("proxy config requires upstreams, domains, and policies"))
	}
	for _, item := range in.Policies {
		policy, err := parsePolicy(item, env, allowFailOpen)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if _, ok := cfg.Policies[policy.Name]; ok {
			errs = append(errs, fmt.Errorf("duplicate policy %s", policy.Name))
			continue
		}
		cfg.Policies[policy.Name] = policy
	}
	for _, item := range in.Upstreams {
		up, err := parseUpstream(item, env, cfg.AllowLoopback)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if _, ok := cfg.Upstreams[up.Name]; ok {
			errs = append(errs, fmt.Errorf("duplicate upstream %s", up.Name))
			continue
		}
		cfg.Upstreams[up.Name] = up
	}
	seenRoute := map[string]struct{}{}
	for _, item := range in.Domains {
		domain, err := parseDomain(item, cfg, seenRoute)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if _, ok := cfg.byHost[domain.Host]; ok {
			errs = append(errs, fmt.Errorf("duplicate domain %s", domain.Host))
			continue
		}
		cfg.byHost[domain.Host] = domain
		cfg.Domains = append(cfg.Domains, domain)
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return cfg, nil
}

func (c *Config) domain(host string) (*Domain, bool) {
	d, ok := c.byHost[host]
	return d, ok
}

func (p *Policy) active(now time.Time) bool {
	if p == nil || !p.Enabled {
		return false
	}
	if !p.ActiveFrom.IsZero() && now.Before(p.ActiveFrom) {
		return false
	}
	if !p.ActiveUntil.IsZero() && !now.Before(p.ActiveUntil) {
		return false
	}
	return true
}

func parsePolicy(in policyFile, env config.Env, allowFailOpen bool) (*Policy, error) {
	if !queueIDPattern(in.Name) {
		return nil, fmt.Errorf("policy name %q must be 1-64 letters, digits, or hyphens", in.Name)
	}
	action := strings.ToLower(strings.TrimSpace(in.Action))
	switch action {
	case actionBypass, actionReject, actionQueue:
	default:
		return nil, fmt.Errorf("policy %s action must be bypass, reject, or queue", in.Name)
	}
	policy := &Policy{
		Name:        in.Name,
		Description: in.Description,
		Action:      action,
		Enabled:     true,
		OnError:     errorClosed,
		Replay:      replaySession,
		Campaign:    in.Campaign,
		Priority:    in.Priority,
	}
	if in.Enabled != nil {
		policy.Enabled = *in.Enabled
	}
	if in.Campaign != "" && !queueIDPattern(in.Campaign) {
		return nil, fmt.Errorf("policy %s campaign id is invalid", in.Name)
	}
	var err error
	if in.ActiveFrom != "" {
		policy.ActiveFrom, err = time.Parse(time.RFC3339, in.ActiveFrom)
		if err != nil {
			return nil, fmt.Errorf("policy %s active_from: %w", in.Name, err)
		}
	}
	if in.ActiveUntil != "" {
		policy.ActiveUntil, err = time.Parse(time.RFC3339, in.ActiveUntil)
		if err != nil {
			return nil, fmt.Errorf("policy %s active_until: %w", in.Name, err)
		}
	}
	if !policy.ActiveFrom.IsZero() && !policy.ActiveUntil.IsZero() && !policy.ActiveUntil.After(policy.ActiveFrom) {
		return nil, fmt.Errorf("policy %s active_until must be after active_from", in.Name)
	}
	if action != actionQueue {
		if in.OnError != "" || in.Discipline != "" || in.Capacity != 0 || in.AdmissionCount != 0 || in.AdmissionWindow != "" || in.MaxAdmitted != 0 || in.SessionTTL != "" || in.AdmissionTTL != "" || in.TokenTTL != "" || in.Replay != "" || in.Overflow != "" || in.Priority != 0 || in.MaxPriority != 0 || in.Campaign != "" || strings.TrimSpace(in.WaitingMessage) != "" {
			return nil, fmt.Errorf("policy %s sets queue fields without action queue", in.Name)
		}
		return policy, nil
	}
	if in.OnError != "" {
		switch strings.ToLower(in.OnError) {
		case errorClosed, errorOpen:
			policy.OnError = strings.ToLower(in.OnError)
		default:
			return nil, fmt.Errorf("policy %s on_error must be closed or open", in.Name)
		}
	}
	if policy.OnError == errorOpen && env == config.EnvProduction && !allowFailOpen {
		return nil, fmt.Errorf("policy %s fail-open requires SURGEFRONT_ALLOW_FAIL_OPEN=true", in.Name)
	}
	if in.Overflow != "" && strings.ToLower(in.Overflow) != "reject" {
		return nil, fmt.Errorf("policy %s overflow must be reject", in.Name)
	}
	if in.Replay != "" {
		switch strings.ToLower(in.Replay) {
		case replaySession, replayOnce:
			policy.Replay = strings.ToLower(in.Replay)
		default:
			return nil, fmt.Errorf("policy %s replay must be session or single_use", in.Name)
		}
	}
	discipline := queue.FIFO
	if in.Discipline != "" {
		discipline = queue.Discipline(strings.ToLower(in.Discipline))
	}
	window, err := time.ParseDuration(in.AdmissionWindow)
	if err != nil {
		return nil, fmt.Errorf("policy %s admission_window: %w", in.Name, err)
	}
	sessionTTL, err := time.ParseDuration(in.SessionTTL)
	if err != nil {
		return nil, fmt.Errorf("policy %s session_ttl: %w", in.Name, err)
	}
	admissionTTL, err := time.ParseDuration(in.AdmissionTTL)
	if err != nil {
		return nil, fmt.Errorf("policy %s admission_ttl: %w", in.Name, err)
	}
	tokenTTL := admissionTTL
	if in.TokenTTL != "" {
		tokenTTL, err = time.ParseDuration(in.TokenTTL)
		if err != nil {
			return nil, fmt.Errorf("policy %s token_ttl: %w", in.Name, err)
		}
	}
	if tokenTTL > admissionTTL {
		return nil, fmt.Errorf("policy %s token_ttl must not exceed admission_ttl", in.Name)
	}
	policy.TokenTTL = tokenTTL
	policy.Queue = queue.Spec{
		ID:              in.Name,
		Discipline:      discipline,
		Capacity:        in.Capacity,
		AdmissionCount:  in.AdmissionCount,
		AdmissionWindow: window,
		MaxAdmitted:     in.MaxAdmitted,
		SessionTTL:      sessionTTL,
		AdmissionTTL:    admissionTTL,
		MaxPriority:     in.MaxPriority,
		Enabled:         policy.Enabled,
	}
	if err := policy.Queue.Validate(); err != nil {
		return nil, fmt.Errorf("policy %s: %w", in.Name, err)
	}
	if discipline == queue.FIFO && in.Priority != 0 {
		return nil, fmt.Errorf("policy %s fifo priority must be 0", in.Name)
	}
	if discipline == queue.Priority && (in.Priority < 0 || in.Priority > in.MaxPriority) {
		return nil, fmt.Errorf("policy %s priority must be within max_priority", in.Name)
	}
	message := strings.TrimSpace(in.WaitingMessage)
	if len(message) > 400 {
		return nil, fmt.Errorf("policy %s waiting_message must be at most 400 characters", in.Name)
	}
	policy.WaitingMessage = message
	return policy, nil
}

func parseUpstream(in upstreamFile, env config.Env, allowLoopback bool) (*Upstream, error) {
	if !queueIDPattern(in.Name) {
		return nil, fmt.Errorf("upstream name %q is invalid", in.Name)
	}
	u, err := url.Parse(in.URL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, fmt.Errorf("upstream %s url must be an absolute http or https url", in.Name)
	}
	if u.User != nil {
		return nil, fmt.Errorf("upstream %s url must not include userinfo", in.Name)
	}
	if u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return nil, fmt.Errorf("upstream %s url must not include a path, query, or fragment", in.Name)
	}
	u.Path = ""
	host := u.Hostname()
	if ip := net.ParseIP(host); ip != nil && !ipAllowed(ip, allowLoopback) {
		return nil, fmt.Errorf("upstream %s address is blocked", in.Name)
	}
	if in.InsecureTLS && env == config.EnvProduction {
		return nil, fmt.Errorf("upstream %s insecure_skip_verify is rejected in production", in.Name)
	}
	up := &Upstream{Name: in.Name, URL: u, HealthPath: in.HealthPath, InsecureTLS: in.InsecureTLS}
	if in.HealthPath != "" {
		if _, err := canonicalize(in.HealthPath); err != nil {
			return nil, fmt.Errorf("upstream %s health_path: %w", in.Name, err)
		}
		up.HealthInterval = 10 * time.Second
		if in.HealthInterval != "" {
			d, err := time.ParseDuration(in.HealthInterval)
			if err != nil || d < time.Second || d > time.Minute {
				return nil, fmt.Errorf("upstream %s health_interval must be between 1s and 1m", in.Name)
			}
			up.HealthInterval = d
		}
	}
	var herr error
	up.RequestSet, up.RequestRemove, herr = parseHeaders(in.Name, "request", in.Request)
	if herr != nil {
		return nil, herr
	}
	up.ResponseSet, up.ResponseRemove, herr = parseHeaders(in.Name, "response", in.Response)
	if herr != nil {
		return nil, herr
	}
	return up, nil
}

func parseDomain(in domainFile, cfg *Config, seen map[string]struct{}) (*Domain, error) {
	host := strings.ToLower(strings.TrimSpace(in.Host))
	if !validHost(host) {
		return nil, fmt.Errorf("domain host %q is invalid", in.Host)
	}
	if _, ok := cfg.Upstreams[in.Upstream]; !ok {
		return nil, fmt.Errorf("domain %s upstream %s does not exist", host, in.Upstream)
	}
	if _, ok := cfg.Policies[in.DefaultPolicy]; !ok {
		return nil, fmt.Errorf("domain %s default policy %s does not exist", host, in.DefaultPolicy)
	}
	brand, err := parseBrand(host, in.WaitingRoom)
	if err != nil {
		return nil, err
	}
	domain := &Domain{Host: host, Upstream: in.Upstream, DefaultPolicy: in.DefaultPolicy, Brand: brand}
	for i, route := range in.Routes {
		parsed, err := parseRoute(host, i, route, cfg, seen)
		if err != nil {
			return nil, err
		}
		domain.Routes = append(domain.Routes, parsed)
	}
	return domain, nil
}

func parseRoute(host string, index int, in routeFile, cfg *Config, seen map[string]struct{}) (Route, error) {
	p, err := canonicalize(in.Path)
	if err != nil {
		return Route{}, fmt.Errorf("domain %s route %q: %w", host, in.Path, err)
	}
	kind := matchPrefix
	if in.Match != "" {
		kind = strings.ToLower(in.Match)
	}
	if kind != matchExact && kind != matchPrefix {
		return Route{}, fmt.Errorf("domain %s route %s match must be exact or prefix", host, p)
	}
	if _, ok := cfg.Policies[in.Policy]; !ok {
		return Route{}, fmt.Errorf("domain %s route %s policy %s does not exist", host, p, in.Policy)
	}
	methods := map[string]struct{}{}
	methodKey := "*"
	for _, method := range in.Methods {
		method = strings.ToUpper(strings.TrimSpace(method))
		if method == "" || strings.ContainsFunc(method, func(r rune) bool { return r < 'A' || r > 'Z' }) {
			return Route{}, fmt.Errorf("domain %s route %s has an invalid method", host, p)
		}
		methods[method] = struct{}{}
	}
	if len(methods) > 0 {
		names := make([]string, 0, len(methods))
		for method := range methods {
			names = append(names, method)
		}
		sort.Strings(names)
		methodKey = strings.Join(names, ",")
	}
	key := host + " " + kind + " " + p + " " + methodKey
	if _, ok := seen[key]; ok {
		return Route{}, fmt.Errorf("domain %s repeats route %s %s", host, kind, p)
	}
	seen[key] = struct{}{}
	return Route{Path: p, Match: kind, Methods: methods, Policy: in.Policy, Stream: in.Stream, index: index}, nil
}

func parseHeaders(upstream, side string, in headerFile) (http.Header, []string, error) {
	set := http.Header{}
	for name, value := range in.Set {
		if err := validHeader(name, value); err != nil {
			return nil, nil, fmt.Errorf("upstream %s %s header: %w", upstream, side, err)
		}
		set.Set(name, value)
	}
	var remove []string
	for _, name := range in.Remove {
		if err := validHeader(name, "x"); err != nil {
			return nil, nil, fmt.Errorf("upstream %s %s header: %w", upstream, side, err)
		}
		remove = append(remove, http.CanonicalHeaderKey(name))
	}
	return set, remove, nil
}

func validHeader(name, value string) error {
	if name == "" || strings.ContainsAny(name, " \t\r\n:") || strings.ContainsAny(value, "\r\n") {
		return errors.New("invalid header")
	}
	switch http.CanonicalHeaderKey(name) {
	case "Host", "Connection", "Content-Length", "Transfer-Encoding", "Upgrade", "Proxy-Authorization", "Proxy-Authenticate", "Te", "Trailer", "Keep-Alive":
		return fmt.Errorf("%s cannot be rewritten", name)
	default:
		return nil
	}
}

func parseDuration(name, raw string, min, max time.Duration, errs *[]error) time.Duration {
	d, err := time.ParseDuration(raw)
	if err != nil {
		*errs = append(*errs, fmt.Errorf("%s: %w", name, err))
		return min
	}
	if d < min || d > max {
		*errs = append(*errs, fmt.Errorf("%s must be between %s and %s", name, min, max))
		return min
	}
	return d
}

func parseNet(raw string) (*net.IPNet, error) {
	if strings.Contains(raw, "/") {
		_, n, err := net.ParseCIDR(raw)
		if err != nil {
			return nil, fmt.Errorf("trusted proxy %q: %w", raw, err)
		}
		return n, nil
	}
	ip := net.ParseIP(raw)
	if ip == nil {
		return nil, fmt.Errorf("trusted proxy %q is invalid", raw)
	}
	bits := 32
	if ip.To4() == nil {
		bits = 128
	}
	return &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)}, nil
}

func validHost(host string) bool {
	if host == "" || len(host) > 253 || strings.ContainsAny(host, " /\\@*?%#:") {
		return false
	}
	return true
}

func defaultBrand() Brand {
	return Brand{
		Title:     "Waiting room",
		Message:   "You are in line. Keep this page open. It updates on its own.",
		Primary:   "#1F4B99",
		Secondary: "#F4F7FB",
		Text:      "#102033",
	}
}

func parseBrand(host string, in *waitingRoomFile) (Brand, error) {
	brand := defaultBrand()
	if in == nil {
		return brand, nil
	}
	if title := strings.TrimSpace(in.Title); title != "" {
		if len(title) > 80 {
			return Brand{}, fmt.Errorf("domain %s waiting room title must be at most 80 characters", host)
		}
		brand.Title = title
	}
	if message := strings.TrimSpace(in.Message); message != "" {
		if len(message) > 400 {
			return Brand{}, fmt.Errorf("domain %s waiting room message must be at most 400 characters", host)
		}
		brand.Message = message
	}
	if in.LogoURL != "" {
		logo, err := parseLogo(in.LogoURL)
		if err != nil {
			return Brand{}, fmt.Errorf("domain %s waiting room: %w", host, err)
		}
		brand.LogoURL = logo
	}
	if in.Primary != "" || in.Secondary != "" || in.Text != "" {
		primary, err := parseColor("primary_color", in.Primary)
		if err != nil {
			return Brand{}, fmt.Errorf("domain %s waiting room: %w", host, err)
		}
		secondary, err := parseColor("secondary_color", in.Secondary)
		if err != nil {
			return Brand{}, fmt.Errorf("domain %s waiting room: %w", host, err)
		}
		text, err := parseColor("text_color", in.Text)
		if err != nil {
			return Brand{}, fmt.Errorf("domain %s waiting room: %w", host, err)
		}
		brand.Primary, brand.Secondary, brand.Text = primary, secondary, text
	}
	if err := brandContrast(brand); err != nil {
		return Brand{}, fmt.Errorf("domain %s waiting room: %w", host, err)
	}
	return brand, nil
}

func parseLogo(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 300 {
		return "", errors.New("logo_url must be an https URL of at most 300 characters")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return "", errors.New("logo_url must be an https URL")
	}
	return u.String(), nil
}

func parseColor(name, raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if len(raw) != 7 || raw[0] != '#' {
		return "", fmt.Errorf("%s must be a #RRGGBB color", name)
	}
	for _, c := range raw[1:] {
		switch {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'f', c >= 'A' && c <= 'F':
		default:
			return "", fmt.Errorf("%s must be a #RRGGBB color", name)
		}
	}
	return strings.ToUpper(raw), nil
}

func brandContrast(brand Brand) error {
	if ratio := contrast(brand.Text, brand.Secondary); ratio < 4.5 {
		return fmt.Errorf("text_color and secondary_color contrast is %.2f; it must be at least 4.5", ratio)
	}
	if ratio := contrast(brand.Primary, brand.Secondary); ratio < 4.5 {
		return fmt.Errorf("primary_color and secondary_color contrast is %.2f; it must be at least 4.5", ratio)
	}
	return nil
}

func contrast(a, b string) float64 {
	l1, l2 := luminance(a), luminance(b)
	if l1 < l2 {
		l1, l2 = l2, l1
	}
	return (l1 + 0.05) / (l2 + 0.05)
}

func luminance(hex string) float64 {
	r := channel(hex[1:3])
	g := channel(hex[3:5])
	b := channel(hex[5:7])
	return 0.2126*r + 0.7152*g + 0.0722*b
}

func channel(hex string) float64 {
	n, _ := strconv.ParseUint(hex, 16, 8)
	c := float64(n) / 255
	if c <= 0.04045 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

func queueIDPattern(id string) bool {
	if len(id) < 1 || len(id) > 64 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-':
			if i == 0 && c == '-' {
				return false
			}
		default:
			return false
		}
	}
	return true
}
