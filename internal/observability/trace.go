package observability

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

type spanContextKey struct{}

// WithSpan stores the server span on ctx until the access log exports it.
func WithSpan(ctx context.Context, span Span) context.Context {
	return context.WithValue(ctx, spanContextKey{}, span)
}

// SpanFrom returns the server span stored by WithSpan.
func SpanFrom(ctx context.Context) (Span, bool) {
	span, ok := ctx.Value(spanContextKey{}).(Span)
	return span, ok
}

// Span is one server span exported as OTLP/HTTP JSON.
type Span struct {
	TraceID  string
	SpanID   string
	ParentID string
	Name     string
	Start    time.Time
	End      time.Time
	Status   int
	Method   string
	Route    string
}

type settings struct {
	token    string
	endpoint string
	client   *http.Client
}

var (
	settingsMu sync.RWMutex
	active     settings
	spans      chan Span
	exportOnce sync.Once
)

// Configure stores the metrics bearer token and the OpenTelemetry collector origin.
// An empty endpoint keeps trace ids on the request and does not export spans.
// A set endpoint receives POST {endpoint}/v1/traces as OTLP/HTTP JSON.
func Configure(token, endpoint string) error {
	endpoint = strings.TrimRight(strings.TrimSpace(endpoint), "/")
	if endpoint != "" {
		parsed, err := url.Parse(endpoint)
		if err != nil || parsed.Host == "" || parsed.User != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			return errString("SURGEFRONT_OTLP_ENDPOINT must be an http or https origin without userinfo")
		}
	}
	settingsMu.Lock()
	active.token = token
	active.endpoint = endpoint
	if endpoint != "" && active.client == nil {
		active.client = &http.Client{Timeout: 2 * time.Second}
	}
	settingsMu.Unlock()
	if endpoint != "" {
		exportOnce.Do(func() {
			spans = make(chan Span, 256)
			go exportLoop()
		})
	}
	return nil
}

func currentToken() string {
	settingsMu.RLock()
	defer settingsMu.RUnlock()
	return active.token
}

func currentEndpoint() (string, *http.Client) {
	settingsMu.RLock()
	defer settingsMu.RUnlock()
	return active.endpoint, active.client
}

type errString string

func (e errString) Error() string { return string(e) }

// Begin starts a server span. A valid W3C traceparent keeps its trace id.
func Begin(traceparent string) (traceID, spanID, parentID string) {
	traceID, parentID, ok := parseTraceparent(traceparent)
	spanID = randomHex(8)
	if !ok {
		return randomHex(16), spanID, ""
	}
	return traceID, spanID, parentID
}

// Export queues a span for the collector. A full buffer drops the span.
func Export(span Span) {
	endpoint, _ := currentEndpoint()
	if endpoint == "" || spans == nil || span.TraceID == "" {
		return
	}
	select {
	case spans <- span:
	default:
		TraceDropped()
	}
}

func exportLoop() {
	for span := range spans {
		postSpan(span)
	}
}

func postSpan(span Span) {
	endpoint, client := currentEndpoint()
	if endpoint == "" || client == nil {
		return
	}
	raw, err := json.Marshal(otlp(span))
	if err != nil {
		return
	}
	req, err := http.NewRequest(http.MethodPost, endpoint+"/v1/traces", bytes.NewReader(raw))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
}

func otlp(span Span) map[string]any {
	item := map[string]any{
		"traceId":           span.TraceID,
		"spanId":            span.SpanID,
		"name":              span.Name,
		"kind":              2,
		"startTimeUnixNano": strconv.FormatInt(unixNano(span.Start), 10),
		"endTimeUnixNano":   strconv.FormatInt(unixNano(span.End), 10),
		"attributes": []any{
			map[string]any{"key": "http.request.method", "value": map[string]any{"stringValue": span.Method}},
			map[string]any{"key": "http.route", "value": map[string]any{"stringValue": span.Route}},
			map[string]any{"key": "http.response.status_code", "value": map[string]any{"intValue": span.Status}},
		},
	}
	if span.ParentID != "" {
		item["parentSpanId"] = span.ParentID
	}
	return map[string]any{
		"resourceSpans": []any{
			map[string]any{
				"resource": map[string]any{
					"attributes": []any{
						map[string]any{"key": "service.name", "value": map[string]any{"stringValue": "surgefront"}},
					},
				},
				"scopeSpans": []any{
					map[string]any{
						"scope": map[string]any{"name": "surgefront"},
						"spans": []any{item},
					},
				},
			},
		},
	}
}

func unixNano(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	n := t.UnixNano()
	if n < 0 {
		return 0
	}
	return n
}

func parseTraceparent(header string) (traceID, spanID string, ok bool) {
	parts := strings.Split(header, "-")
	if len(parts) != 4 || parts[0] != "00" || len(parts[1]) != 32 || len(parts[2]) != 16 || len(parts[3]) != 2 {
		return "", "", false
	}
	if !lowerHex(parts[1]) || !lowerHex(parts[2]) || allZero(parts[1]) || allZero(parts[2]) {
		return "", "", false
	}
	return parts[1], parts[2], true
}

func lowerHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'f':
		default:
			return false
		}
	}
	return true
}

func allZero(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != '0' {
			return false
		}
	}
	return true
}

func randomHex(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return strings.Repeat("ab", n)
	}
	return hex.EncodeToString(buf)
}

// Traceparent formats a W3C traceparent for the response.
func Traceparent(traceID, spanID string) string {
	if len(traceID) != 32 || len(spanID) != 16 {
		return ""
	}
	return "00-" + traceID + "-" + spanID + "-01"
}
