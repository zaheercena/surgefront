package control

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/zaheercena/surgefront/internal/proxy"
	"github.com/zaheercena/surgefront/internal/queue"
)

var (
	slugPattern = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
	namePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,63}$`)
	uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
)

var knownScopes = map[string]bool{
	ScopeRead: true, ScopeWrite: true, ScopeAdmit: true, ScopeKeys: true,
}

func normalizeScopes(in []string) ([]string, error) {
	if len(in) == 0 {
		return nil, invalid("at least one scope is required")
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, scope := range in {
		if !knownScopes[scope] || seen[scope] {
			return nil, invalid("scope is unknown or repeated")
		}
		seen[scope] = true
		out = append(out, scope)
	}
	return out, nil
}

func decodeJSON(body []byte, dest any) error {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dest); err != nil {
		return invalid("request body is invalid")
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return invalid("request body is invalid")
	}
	return nil
}

func validName(name string) error {
	if !namePattern.MatchString(name) {
		return invalid("name must be 1-64 letters, digits, or hyphens")
	}
	return nil
}

func validHost(host string) error {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" || len(host) > 253 || strings.HasSuffix(host, ".") || strings.ContainsAny(host, " /\\@*?%#:") {
		return invalid("host is invalid")
	}
	return nil
}

func normalizeHost(host string) (string, error) {
	host = strings.ToLower(strings.TrimSpace(host))
	if err := validHost(host); err != nil {
		return "", err
	}
	return host, nil
}

type upstreamInput struct {
	Name           string `json:"name"`
	URL            string `json:"url"`
	HealthPath     string `json:"health_path"`
	HealthInterval string `json:"health_interval"`
}

func normalizeUpstream(body []byte) (upstreamInput, *int64, error) {
	var in upstreamInput
	if err := decodeJSON(body, &in); err != nil {
		return in, nil, err
	}
	in.Name = strings.TrimSpace(in.Name)
	in.URL = strings.TrimSpace(in.URL)
	in.HealthPath = strings.TrimSpace(in.HealthPath)
	if err := validName(in.Name); err != nil {
		return in, nil, err
	}
	if err := proxy.ParseUpstreamURL(in.URL, false); err != nil {
		return in, nil, invalid("upstream url is not allowed")
	}
	var interval *int64
	if in.HealthPath == "" && in.HealthInterval != "" {
		return in, nil, invalid("health_interval requires health_path")
	}
	if in.HealthPath != "" {
		path, err := proxy.CanonicalPath(in.HealthPath)
		if err != nil {
			return in, nil, invalid("health_path is invalid")
		}
		in.HealthPath = path
		window := 10 * time.Second
		if in.HealthInterval != "" {
			parsed, err := time.ParseDuration(in.HealthInterval)
			if err != nil {
				return in, nil, invalid("health_interval is invalid")
			}
			window = parsed
		}
		if window < time.Second || window > time.Minute {
			return in, nil, invalid("health_interval must be between 1s and 1m")
		}
		ms := window.Milliseconds()
		interval = &ms
		in.HealthInterval = window.String()
	}
	return in, interval, nil
}

type queueInput struct {
	Discipline      string `json:"discipline"`
	Capacity        int    `json:"capacity"`
	AdmissionCount  int    `json:"admission_count"`
	AdmissionWindow string `json:"admission_window"`
	MaxAdmitted     int    `json:"max_admitted"`
	SessionTTL      string `json:"session_ttl"`
	AdmissionTTL    string `json:"admission_ttl"`
	TokenTTL        string `json:"token_ttl"`
	MaxPriority     int    `json:"max_priority"`
	Priority        *int   `json:"priority"`
	Replay          string `json:"replay"`
	Overflow        string `json:"overflow"`
	OnError         string `json:"on_error"`
}

type policyInput struct {
	Name        string      `json:"name"`
	Description *string     `json:"description"`
	Action      string      `json:"action"`
	Enabled     *bool       `json:"enabled"`
	ActiveFrom  *time.Time  `json:"active_from"`
	ActiveUntil *time.Time  `json:"active_until"`
	Queue       *queueInput `json:"queue"`
}

type normalizedPolicy struct {
	Name        string
	Description string
	Action      string
	Enabled     bool
	ActiveFrom  *time.Time
	ActiveUntil *time.Time
	Queue       *QueueView
	window      time.Duration
	sessionTTL  time.Duration
	admission   time.Duration
	token       time.Duration
}

func normalizePolicy(body []byte) (normalizedPolicy, error) {
	var in policyInput
	if err := decodeJSON(body, &in); err != nil {
		return normalizedPolicy{}, err
	}
	out := normalizedPolicy{
		Name:    strings.TrimSpace(in.Name),
		Action:  strings.ToLower(strings.TrimSpace(in.Action)),
		Enabled: true,
	}
	if err := validName(out.Name); err != nil {
		return normalizedPolicy{}, err
	}
	if in.Description != nil {
		out.Description = strings.TrimSpace(*in.Description)
		if len(out.Description) > 2000 {
			return normalizedPolicy{}, invalid("description must be at most 2000 characters")
		}
	}
	if in.Enabled != nil {
		out.Enabled = *in.Enabled
	}
	if in.ActiveFrom != nil && in.ActiveUntil != nil && !in.ActiveFrom.Before(*in.ActiveUntil) {
		return normalizedPolicy{}, invalid("active_from must be before active_until")
	}
	out.ActiveFrom = in.ActiveFrom
	out.ActiveUntil = in.ActiveUntil
	switch out.Action {
	case "bypass", "reject":
		if in.Queue != nil {
			return normalizedPolicy{}, invalid("queue settings are only allowed when action is queue")
		}
		return out, nil
	case "queue":
		if in.Queue == nil {
			return normalizedPolicy{}, invalid("queue settings are required")
		}
	default:
		return normalizedPolicy{}, invalid("action must be bypass, reject, or queue")
	}
	q := in.Queue
	if q.Replay == "" {
		q.Replay = "session"
	}
	if q.Overflow == "" {
		q.Overflow = "reject"
	}
	if q.OnError == "" {
		q.OnError = "closed"
	}
	priority := 0
	if q.Priority != nil {
		priority = *q.Priority
	}
	window, err := time.ParseDuration(q.AdmissionWindow)
	if err != nil {
		return normalizedPolicy{}, invalid("admission_window is invalid")
	}
	session, err := time.ParseDuration(q.SessionTTL)
	if err != nil {
		return normalizedPolicy{}, invalid("session_ttl is invalid")
	}
	admission, err := time.ParseDuration(q.AdmissionTTL)
	if err != nil {
		return normalizedPolicy{}, invalid("admission_ttl is invalid")
	}
	token := admission
	if q.TokenTTL != "" {
		token, err = time.ParseDuration(q.TokenTTL)
		if err != nil {
			return normalizedPolicy{}, invalid("token_ttl is invalid")
		}
	}
	if token > admission {
		return normalizedPolicy{}, invalid("token_ttl must not exceed admission_ttl")
	}
	spec := queue.Spec{
		ID:              "policy",
		Discipline:      queue.Discipline(q.Discipline),
		Capacity:        q.Capacity,
		AdmissionCount:  q.AdmissionCount,
		AdmissionWindow: window,
		MaxAdmitted:     q.MaxAdmitted,
		SessionTTL:      session,
		AdmissionTTL:    admission,
		MaxPriority:     q.MaxPriority,
		Enabled:         out.Enabled,
	}
	if err := spec.Validate(); err != nil {
		return normalizedPolicy{}, invalid(err.Error())
	}
	if q.Discipline == "fifo" && priority != 0 {
		return normalizedPolicy{}, invalid("fifo priority must be 0")
	}
	if priority < 0 || priority > q.MaxPriority {
		return normalizedPolicy{}, invalid("priority is outside the policy maximum")
	}
	if q.Overflow != "reject" || (q.Replay != "session" && q.Replay != "single_use") || (q.OnError != "closed" && q.OnError != "open") {
		return normalizedPolicy{}, invalid("replay, overflow, or on_error is invalid")
	}
	out.Queue = &QueueView{
		Discipline:      q.Discipline,
		Capacity:        q.Capacity,
		AdmissionCount:  q.AdmissionCount,
		AdmissionWindow: window.String(),
		MaxAdmitted:     q.MaxAdmitted,
		SessionTTL:      session.String(),
		AdmissionTTL:    admission.String(),
		TokenTTL:        token.String(),
		MaxPriority:     q.MaxPriority,
		Priority:        priority,
		Replay:          q.Replay,
		Overflow:        q.Overflow,
		OnError:         q.OnError,
	}
	out.window = window
	out.sessionTTL = session
	out.admission = admission
	out.token = token
	return out, nil
}

func encodeCursor(t time.Time, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(t.UTC().Format(time.RFC3339Nano) + "|" + id))
}

func decodeCursor(s string) (*time.Time, *string, error) {
	if s == "" {
		return nil, nil, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, nil, invalid("cursor is invalid")
	}
	stamp, id, ok := strings.Cut(string(raw), "|")
	if !ok || !uuidPattern.MatchString(id) {
		return nil, nil, invalid("cursor is invalid")
	}
	t, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil {
		return nil, nil, invalid("cursor is invalid")
	}
	return &t, &id, nil
}

func trimPage[T any](items []T, limit int, at func(T) time.Time, id func(T) string) Result {
	next := ""
	if len(items) > limit {
		items = items[:limit]
		last := items[len(items)-1]
		next = encodeCursor(at(last), id(last))
	}
	return Result{Status: 200, Body: pageBody{Data: items, NextCursor: next}}
}
