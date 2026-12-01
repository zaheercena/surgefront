package proxy

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/zaheercena/surgefront/internal/httpx"
	"github.com/zaheercena/surgefront/internal/logging"
	"github.com/zaheercena/surgefront/internal/queue"
)

const roomPrefix = "/__surgefront"

//go:embed room.css room.js
var roomFiles embed.FS

var roomTemplate = template.Must(template.New("room").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="referrer" content="no-referrer">
<title>{{.Title}}</title>
<link rel="stylesheet" href="/__surgefront/room.css">
<style nonce="{{.Nonce}}">:root{--sf-primary:{{.Primary}};--sf-secondary:{{.Secondary}};--sf-text:{{.Text}}}</style>
{{if .Refresh}}<noscript><meta http-equiv="refresh" content="5"></noscript>{{end}}
</head>
<body>
<main id="room" class="card" data-live="{{if .Live}}true{{end}}" data-target="{{.Target}}" data-status="{{.StatusURL}}" data-events="{{.EventsURL}}">
{{if .Logo}}<img class="logo" src="{{.Logo}}" alt="">{{end}}
<h1 tabindex="-1" autofocus>{{.Title}}</h1>
<p>{{.Message}}</p>
{{if .Left}}
<p role="status">You have left the line.</p>
<p><a class="return" href="{{.Target}}">Return to the page</a></p>
{{else}}
<p id="status" role="status" aria-live="polite" aria-atomic="true">{{.StatusText}}</p>
{{if .ShowProgress}}{{if .Indeterminate}}<progress id="progress" aria-label="Place in line" aria-valuetext="{{.StatusText}}"></progress>{{else}}<progress id="progress" max="100" value="{{.Progress}}" aria-label="Place in line" aria-valuemin="0" aria-valuemax="100" aria-valuenow="{{.Progress}}" aria-valuetext="{{.StatusText}}"></progress>{{end}}{{end}}
{{if .Live}}<form method="post" action="{{.LeaveURL}}"><button type="submit">Leave the line</button></form>{{end}}
<p id="again"{{if .Live}} hidden{{end}}><a class="return" href="{{.Target}}">Return to the page</a></p>
{{if .Live}}<script src="/__surgefront/room.js"></script>{{end}}
{{end}}
</main>
</body>
</html>
`))

type roomTarget struct {
	target   string
	method   string
	selected decision
}

type roomView struct {
	State         string `json:"state"`
	Position      int    `json:"position,omitempty"`
	WaitingAhead  int    `json:"waiting_ahead,omitempty"`
	EstimateKnown bool   `json:"estimate_known,omitempty"`
	EstimatedWait int64  `json:"estimated_wait_ms,omitempty"`
	Progress      *int   `json:"progress,omitempty"`
	RetryAfter    int    `json:"retry_after_ms,omitempty"`
	Redirect      string `json:"redirect,omitempty"`
	Message       string `json:"message,omitempty"`
}

type roomPage struct {
	Title         string
	Message       string
	Logo          string
	Primary       string
	Secondary     string
	Text          string
	Nonce         string
	Target        string
	StatusURL     string
	EventsURL     string
	LeaveURL      string
	StatusText    string
	Progress      int
	Indeterminate bool
	Live          bool
	Refresh       bool
	Left          bool
	ShowProgress  bool
}

func isRoomPath(path string) bool {
	return path == roomPrefix || strings.HasPrefix(path, roomPrefix+"/")
}

func (p *Proxy) enterRoom(w http.ResponseWriter, r *http.Request, sid, target string, ttl time.Duration, secure bool) {
	p.setCookie(w, sessionCookie, sid, "/", ttl, secure)
	roomHeaders(w, "")
	http.Redirect(w, r, "/__surgefront/wait?"+roomQuery(target, r.Method), http.StatusSeeOther)
}

func (p *Proxy) serveRoom(w http.ResponseWriter, r *http.Request, domain *Domain, host, path string) {
	switch path {
	case "/__surgefront/room.css":
		p.serveAsset(w, r, "room.css", "text/css; charset=utf-8")
	case "/__surgefront/room.js":
		p.serveAsset(w, r, "room.js", "text/javascript; charset=utf-8")
	case "/__surgefront/wait":
		p.serveWait(w, r, domain, host)
	case "/__surgefront/wait/status":
		p.serveStatus(w, r, domain, host)
	case "/__surgefront/wait/events":
		p.serveEvents(w, r, domain, host)
	case "/__surgefront/wait/leave":
		p.serveLeave(w, r, domain, host)
	default:
		securityHeaders(w)
		httpx.WriteError(w, http.StatusNotFound, "not_found", "not found")
	}
}

func (p *Proxy) serveAsset(w http.ResponseWriter, r *http.Request, name, contentType string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		securityHeaders(w)
		httpx.WriteError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return
	}
	body, err := roomFiles.ReadFile(name)
	if err != nil {
		securityHeaders(w)
		httpx.WriteError(w, http.StatusNotFound, "not_found", "not found")
		return
	}
	roomHeaders(w, "")
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}

func (p *Proxy) serveWait(w http.ResponseWriter, r *http.Request, domain *Domain, host string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		securityHeaders(w)
		httpx.WriteError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return
	}
	target, ok := p.roomTarget(w, r, domain, true)
	if !ok {
		return
	}
	secure := p.secureCookie(r)
	view, code := p.observe(r.Context(), w, r, host, target, secure)
	if code == http.StatusOK && view.State == "admitted" {
		roomHeaders(w, "")
		http.Redirect(w, r, view.Redirect, http.StatusSeeOther)
		return
	}
	p.writePage(w, r, domain, target, view, code, false)
}

func (p *Proxy) serveStatus(w http.ResponseWriter, r *http.Request, domain *Domain, host string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		securityHeaders(w)
		httpx.WriteError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return
	}
	target, ok := p.roomTarget(w, r, domain, false)
	if !ok {
		return
	}
	view, code := p.observe(r.Context(), w, r, host, target, p.secureCookie(r))
	writeRoomJSON(w, view, code)
}

func (p *Proxy) serveEvents(w http.ResponseWriter, r *http.Request, domain *Domain, host string) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		securityHeaders(w)
		httpx.WriteError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return
	}
	target, ok := p.roomTarget(w, r, domain, false)
	if !ok {
		return
	}
	secure := p.secureCookie(r)
	view, code := p.observe(r.Context(), w, r, host, target, secure)
	if code != http.StatusOK {
		writeRoomJSON(w, view, code)
		return
	}
	roomHeaders(w, "")
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write([]byte("retry: 2000\n\n")); err != nil {
		return
	}
	if !writeStatusEvent(w, view) || view.State == "admitted" {
		return
	}
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	deadline := time.Now().Add(2 * time.Minute)
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			if time.Now().After(deadline) {
				return
			}
			view, code = p.observe(r.Context(), w, r, host, target, secure)
			if code != http.StatusOK || !writeStatusEvent(w, view) || view.State == "admitted" {
				return
			}
		}
	}
}

func (p *Proxy) serveLeave(w http.ResponseWriter, r *http.Request, domain *Domain, host string) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		securityHeaders(w)
		httpx.WriteError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return
	}
	if !sameSitePost(r) {
		securityHeaders(w)
		httpx.WriteError(w, http.StatusForbidden, "forbidden", "leave must be sent from this site")
		return
	}
	target, ok := p.roomTarget(w, r, domain, true)
	if !ok {
		return
	}
	if sid := sessionID(r); sid != "" {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		_, _ = p.engine.Leave(ctx, target.selected.policy.Name, sid)
		cancel()
	}
	secure := p.secureCookie(r)
	clearCookie(w, sessionCookie, "/", secure)
	clearCookie(w, sessionCookie, target.selected.pattern, secure)
	clearCookie(w, admitCookie, target.selected.pattern, secure)
	p.writePage(w, r, domain, target, roomView{}, http.StatusOK, true)
}

func (p *Proxy) roomTarget(w http.ResponseWriter, r *http.Request, domain *Domain, html bool) (roomTarget, bool) {
	target, err := parseRoomTarget(r.URL.Query().Get("target"))
	method, ok := roomMethod(r.URL.Query().Get("method"))
	if err != nil || !ok {
		if html {
			writeFixedPage(w, http.StatusBadRequest, "This waiting room link is not valid.")
		} else {
			securityHeaders(w)
			httpx.WriteError(w, http.StatusBadRequest, "bad_target", "target is invalid")
		}
		return roomTarget{}, false
	}
	selected, found := choose(domain, p.cfg.Policies, target, method, func(policy *Policy) bool {
		return policy.active(time.Now())
	})
	if !found || selected.policy.Action != actionQueue {
		if html {
			writeFixedPage(w, http.StatusBadRequest, "This page is not in a waiting room.")
		} else {
			securityHeaders(w)
			httpx.WriteError(w, http.StatusBadRequest, "bad_target", "target is not waiting")
		}
		return roomTarget{}, false
	}
	return roomTarget{target: target, method: method, selected: selected}, true
}

func (p *Proxy) observe(ctx context.Context, w http.ResponseWriter, r *http.Request, host string, target roomTarget, secure bool) (roomView, int) {
	sid := sessionID(r)
	if sid == "" {
		return roomView{State: "expired", Message: "This browser did not keep the waiting-room cookie. Return to the page and try again."}, http.StatusUnauthorized
	}
	call, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	policy := target.selected.policy
	sess, err := p.engine.Touch(call, policy.Name, sid)
	if errors.Is(err, queue.ErrNotFound) || errors.Is(err, queue.ErrInactive) {
		return roomView{State: "expired", Message: "Your place in line expired. Return to the page to join again."}, http.StatusNotFound
	}
	if err != nil {
		p.warn("waiting room status failed", "policy", policy.Name, "error", logging.Redact(err.Error()))
		return roomView{Message: "Admission is unavailable. Try again shortly."}, http.StatusServiceUnavailable
	}
	if sess.State != queue.StateAdmitted {
		if _, admitErr := p.engine.Admit(call, policy.Name, 1); admitErr != nil && !errors.Is(admitErr, queue.ErrClosed) && !errors.Is(admitErr, queue.ErrExpired) {
			p.warn("waiting room admission failed", "policy", policy.Name, "error", logging.Redact(admitErr.Error()))
			return roomView{Message: "Admission is unavailable. Try again shortly."}, http.StatusServiceUnavailable
		}
		sess, err = p.engine.Status(call, policy.Name, sid)
		if errors.Is(err, queue.ErrNotFound) || errors.Is(err, queue.ErrInactive) {
			return roomView{State: "expired", Message: "Your place in line expired. Return to the page to join again."}, http.StatusNotFound
		}
		if err != nil {
			p.warn("waiting room status failed", "policy", policy.Name, "error", logging.Redact(err.Error()))
			return roomView{Message: "Admission is unavailable. Try again shortly."}, http.StatusServiceUnavailable
		}
	}
	p.setCookie(w, sessionCookie, sid, "/", policy.Queue.SessionTTL, secure)
	if sess.State == queue.StateAdmitted {
		issued, _, err := p.issue(policy, target.selected, host, sid)
		if err != nil {
			p.warn("waiting room token failed", "policy", policy.Name, "error", logging.Redact(err.Error()))
			return roomView{Message: "Admission is unavailable. Try again shortly."}, http.StatusServiceUnavailable
		}
		p.setCookie(w, admitCookie, issued, target.selected.pattern, policy.TokenTTL, secure)
		done := 100
		return roomView{State: "admitted", Progress: &done, Redirect: target.target, Message: "You are admitted. Continuing."}, http.StatusOK
	}
	view := roomView{
		State:         "waiting",
		Position:      sess.Position,
		WaitingAhead:  sess.WaitingAhead,
		EstimateKnown: sess.EstimateKnown,
		RetryAfter:    retryAfter(sess),
		Message:       waitingCopy(sess),
	}
	if pct, known := lineProgress(sess); known {
		view.Progress = &pct
	}
	if sess.EstimateKnown {
		view.EstimatedWait = sess.EstimatedWait.Milliseconds()
	}
	return view, http.StatusOK
}

func (p *Proxy) writePage(w http.ResponseWriter, r *http.Request, domain *Domain, target roomTarget, view roomView, code int, left bool) {
	if code == http.StatusServiceUnavailable {
		writeFixedPage(w, code, "Admission is unavailable. Try again shortly.")
		return
	}
	nonce, err := newNonce()
	if err != nil {
		writeFixedPage(w, http.StatusServiceUnavailable, "Admission is unavailable. Try again shortly.")
		return
	}
	query := roomQuery(target.target, target.method)
	brand := domain.Brand
	message := target.selected.policy.WaitingMessage
	if message == "" {
		message = brand.Message
	}
	page := roomPage{
		Title:         brand.Title,
		Message:       message,
		Logo:          brand.LogoURL,
		Primary:       brand.Primary,
		Secondary:     brand.Secondary,
		Text:          brand.Text,
		Nonce:         nonce,
		Target:        target.target,
		StatusURL:     "/__surgefront/wait/status?" + query,
		EventsURL:     "/__surgefront/wait/events?" + query,
		LeaveURL:      "/__surgefront/wait/leave?" + query,
		StatusText:    view.Message,
		Progress:      progressValue(view.Progress),
		Indeterminate: view.State == "waiting" && view.Progress == nil,
		Live:          code == http.StatusOK && view.State == "waiting",
		Refresh:       code == http.StatusOK && view.State == "waiting",
		Left:          left,
		ShowProgress:  code == http.StatusOK && view.State == "waiting",
	}
	roomHeaders(w, roomCSP(nonce, brand.LogoURL != ""))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if code != http.StatusOK {
		w.WriteHeader(code)
	} else {
		w.WriteHeader(http.StatusOK)
	}
	if r.Method == http.MethodHead {
		return
	}
	if err := roomTemplate.Execute(w, page); err != nil && p.logger != nil {
		p.logger.Warn("waiting room render failed", "error", logging.Redact(err.Error()))
	}
}

func writeRoomJSON(w http.ResponseWriter, view roomView, code int) {
	switch code {
	case http.StatusOK:
		securityHeaders(w)
		w.Header().Set("X-Robots-Tag", "noindex")
		httpx.WriteJSON(w, http.StatusOK, view)
	case http.StatusUnauthorized:
		securityHeaders(w)
		httpx.WriteError(w, code, "session_required", view.Message)
	case http.StatusNotFound:
		securityHeaders(w)
		httpx.WriteError(w, code, "session_expired", view.Message)
	default:
		securityHeaders(w)
		httpx.WriteError(w, http.StatusServiceUnavailable, "unavailable", "admission unavailable")
	}
}

func writeStatusEvent(w http.ResponseWriter, view roomView) bool {
	raw, err := json.Marshal(view)
	if err != nil {
		return false
	}
	if _, err := fmt.Fprintf(w, "event: status\ndata: %s\n\n", raw); err != nil {
		return false
	}
	return http.NewResponseController(w).Flush() == nil
}

func writeFixedPage(w http.ResponseWriter, status int, message string) {
	roomHeaders(w, "default-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, "<!DOCTYPE html><html lang=\"en\"><head><meta charset=\"utf-8\"><title>Waiting room</title></head><body><p>%s</p></body></html>", template.HTMLEscapeString(message))
}

func roomHeaders(w http.ResponseWriter, csp string) {
	securityHeaders(w)
	w.Header().Set("X-Robots-Tag", "noindex")
	if csp != "" {
		w.Header().Set("Content-Security-Policy", csp)
	}
}

func roomCSP(nonce string, logo bool) string {
	img := "'none'"
	if logo {
		img = "https:"
	}
	return "default-src 'none'; script-src 'self'; style-src 'self' 'nonce-" + nonce + "'; img-src " + img + "; connect-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"
}

func roomQuery(target, method string) string {
	v := url.Values{}
	v.Set("target", target)
	if method != "" && method != http.MethodGet {
		v.Set("method", method)
	}
	return v.Encode()
}

func parseRoomTarget(raw string) (string, error) {
	if raw == "" || len(raw) > 512 || strings.ContainsAny(raw, "\\?#") || strings.Contains(raw, "://") || strings.HasPrefix(raw, "//") {
		return "", errBadPath
	}
	path, err := canonicalize(raw)
	if err != nil {
		return "", err
	}
	if isRoomPath(path) || path == "/api" || strings.HasPrefix(path, "/api/") {
		return "", errBadPath
	}
	return path, nil
}

func roomMethod(raw string) (string, bool) {
	if raw == "" {
		return http.MethodGet, true
	}
	method := strings.ToUpper(strings.TrimSpace(raw))
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions:
		return method, true
	default:
		return "", false
	}
}

func sameSitePost(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "", "same-origin", "none":
		return true
	default:
		return false
	}
}

func clearCookie(w http.ResponseWriter, name, path string, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    "",
		Path:     path,
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

func newNonce() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func waitingCopy(sess queue.Session) string {
	text := "Your position is " + decimal(sess.Position) + "."
	if sess.EstimateKnown {
		text += " Estimated wait " + waitPhrase(sess.EstimatedWait) + "."
	}
	return text
}

func waitPhrase(d time.Duration) string {
	if d < time.Minute {
		return "less than a minute"
	}
	minutes := int(d.Round(time.Minute) / time.Minute)
	if minutes < 1 {
		minutes = 1
	}
	if minutes == 1 {
		return "about 1 minute"
	}
	return "about " + decimal(minutes) + " minutes"
}

func lineProgress(sess queue.Session) (int, bool) {
	if sess.State == queue.StateAdmitted {
		return 100, true
	}
	if sess.State != queue.StateWaiting || sess.Position < 1 {
		return 0, false
	}
	total := sess.QueueWaiting
	if total < sess.Position {
		total = sess.Position
	}
	if total <= 1 {
		return 0, false
	}
	pct := (total - sess.Position) * 100 / (total - 1)
	if pct < 0 {
		return 0, true
	}
	if pct > 99 {
		return 99, true
	}
	return pct, true
}

func progressValue(pct *int) int {
	if pct == nil {
		return 0
	}
	return *pct
}

func retryAfter(sess queue.Session) int {
	if sess.Position <= 1 || (sess.EstimateKnown && sess.EstimatedWait <= 10*time.Second) {
		return 2000
	}
	if sess.EstimateKnown && sess.EstimatedWait >= time.Minute {
		return 10000
	}
	return 5000
}

func decimal(n int) string {
	return fmt.Sprintf("%d", n)
}
