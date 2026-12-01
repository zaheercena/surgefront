// Package observability records Prometheus metrics and OpenTelemetry traces.
//
// Metric labels use a fixed set of values. Queue gauges are limited to 256
// queue ids. Session ids, hosts, tokens, and raw URLs are not labels.
package observability

import (
	"crypto/sha256"
	"crypto/subtle"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

const maxQueues = 256

var (
	bounds  = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}
	results = []string{
		"admitted", "queued", "rejected", "bypass", "fail_open",
		"error", "unknown_host", "no_route", "room",
	}
	redisOps    = []string{"configure", "join", "leave", "touch", "status", "admit", "cleanup", "delete", "other"}
	validations = []string{"valid", "invalid", "replayed", "revoked"}
)

type histogram struct {
	buckets []atomic.Uint64
	count   atomic.Uint64
	sumBits atomic.Uint64
	mu      sync.Mutex
}

func newHistogram() *histogram {
	return &histogram{buckets: make([]atomic.Uint64, len(bounds)+1)}
}

func (h *histogram) observe(seconds float64) {
	if seconds < 0 {
		seconds = 0
	}
	h.count.Add(1)
	h.mu.Lock()
	h.sumBits.Store(math.Float64bits(math.Float64frombits(h.sumBits.Load()) + seconds))
	h.mu.Unlock()
	for i, bound := range bounds {
		if seconds <= bound {
			h.buckets[i].Add(1)
			return
		}
	}
	h.buckets[len(bounds)].Add(1)
}

func (h *histogram) cumulative() ([]uint64, uint64, float64) {
	cum := make([]uint64, len(h.buckets))
	var running uint64
	for i := range h.buckets {
		running += h.buckets[i].Load()
		cum[i] = running
	}
	return cum, h.count.Load(), math.Float64frombits(h.sumBits.Load())
}

type queueSample struct {
	waiting  int
	admitted int
}

// Registry is one process's metrics.
type Registry struct {
	requests   map[string]*atomic.Uint64
	redisOK    map[string]*atomic.Uint64
	redisErr   map[string]*atomic.Uint64
	validation map[string]*atomic.Uint64
	proxy      *histogram
	wait       *histogram
	upstream   atomic.Uint64
	tracesDrop atomic.Uint64
	queueDrop  atomic.Uint64
	mu         sync.Mutex
	queues     map[string]queueSample
}

func newCounterSet(names []string) map[string]*atomic.Uint64 {
	out := make(map[string]*atomic.Uint64, len(names))
	for _, name := range names {
		out[name] = &atomic.Uint64{}
	}
	return out
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{
		requests:   newCounterSet(results),
		redisOK:    newCounterSet(redisOps),
		redisErr:   newCounterSet(redisOps),
		validation: newCounterSet(validations),
		proxy:      newHistogram(),
		wait:       newHistogram(),
		queues:     map[string]queueSample{},
	}
}

var process = NewRegistry()

// Request counts one classified request. Unknown results are recorded as error.
func Request(result string) { process.Request(result) }

// Request counts one classified request.
func (r *Registry) Request(result string) {
	counter, ok := r.requests[result]
	if !ok {
		counter = r.requests["error"]
	}
	counter.Add(1)
}

// Requests returns the counter for a result. It is safe for tests.
func Requests(result string) uint64 { return process.Requests(result) }

// Requests returns the counter for a result.
func (r *Registry) Requests(result string) uint64 {
	counter := r.requests[result]
	if counter == nil {
		return 0
	}
	return counter.Load()
}

// ProxyDuration records one proxied request's handler time in seconds.
func ProxyDuration(seconds float64) { process.ProxyDuration(seconds) }

// ProxyDuration records one proxied request's handler time in seconds.
func (r *Registry) ProxyDuration(seconds float64) { r.proxy.observe(seconds) }

// Wait records seconds from enqueue until an admission grant.
func Wait(seconds float64) { process.Wait(seconds) }

// Wait records seconds from enqueue until an admission grant.
func (r *Registry) Wait(seconds float64) { r.wait.observe(seconds) }

// UpstreamError counts one failed origin request.
func UpstreamError() { process.upstream.Add(1) }

// Redis counts one queue script. op is limited to the known script names.
func Redis(op string, err error, _ float64) { process.Redis(op, err) }

// Redis counts one queue script.
func (r *Registry) Redis(op string, err error) {
	if _, ok := r.redisOK[op]; !ok {
		op = "other"
	}
	if err != nil {
		r.redisErr[op].Add(1)
		return
	}
	r.redisOK[op].Add(1)
}

// Validation counts one admission-token check.
func Validation(result string) { process.Validation(result) }

// Validation counts one admission-token check.
func (r *Registry) Validation(result string) {
	counter := r.validation[result]
	if counter == nil {
		counter = r.validation["invalid"]
	}
	counter.Add(1)
}

// Queue records the latest waiting and admitted counts for one queue.
// More than 256 distinct ids stop creating series. Existing ids still update.
func Queue(id string, waiting, admitted int) { process.Queue(id, waiting, admitted) }

// Queue records the latest waiting and admitted counts for one queue.
func (r *Registry) Queue(id string, waiting, admitted int) {
	if !safeQueueID(id) || waiting < 0 || admitted < 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.queues[id]; !ok && len(r.queues) >= maxQueues {
		r.queueDrop.Add(1)
		return
	}
	r.queues[id] = queueSample{waiting: waiting, admitted: admitted}
}

// TraceDropped counts a span that was not exported.
func TraceDropped() { process.tracesDrop.Add(1) }

func safeQueueID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '_', c == '-':
		default:
			return false
		}
	}
	return true
}

// ServeHTTP writes the Prometheus text exposition.
// A non-empty token requires Authorization: Bearer with a constant-time compare.
func ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	token := currentToken()
	if token != "" && !tokenMatches(token, bearer(r.Header.Get("Authorization"))) {
		w.Header().Set("WWW-Authenticate", "Bearer")
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	_, _ = io.WriteString(w, process.Text())
}

func bearer(header string) string {
	scheme, token, ok := strings.Cut(header, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	return strings.TrimSpace(token)
}

func tokenMatches(want, got string) bool {
	sum := sha256.Sum256([]byte(want))
	other := sha256.Sum256([]byte(got))
	return subtle.ConstantTimeCompare(sum[:], other[:]) == 1
}

// Text is the Prometheus exposition of this registry.
func (r *Registry) Text() string {
	var b strings.Builder
	b.WriteString("# HELP surgefront_requests_total Incoming requests by result.\n")
	b.WriteString("# TYPE surgefront_requests_total counter\n")
	for _, name := range results {
		writeCounter(&b, "surgefront_requests_total", "result", name, r.requests[name].Load())
	}
	b.WriteString("# HELP surgefront_requests_admitted_total Admitted requests. rate() of this counter is the admission rate.\n")
	b.WriteString("# TYPE surgefront_requests_admitted_total counter\n")
	b.WriteString("surgefront_requests_admitted_total ")
	b.WriteString(strconv.FormatUint(r.requests["admitted"].Load(), 10))
	b.WriteString("\n")
	b.WriteString("# HELP surgefront_requests_queued_total Requests placed in a waiting room.\n")
	b.WriteString("# TYPE surgefront_requests_queued_total counter\n")
	b.WriteString("surgefront_requests_queued_total ")
	b.WriteString(strconv.FormatUint(r.requests["queued"].Load(), 10))
	b.WriteString("\n")
	b.WriteString("# HELP surgefront_requests_rejected_total Requests rejected by policy, a full queue, or no route.\n")
	b.WriteString("# TYPE surgefront_requests_rejected_total counter\n")
	rejected := r.requests["rejected"].Load() + r.requests["unknown_host"].Load() + r.requests["no_route"].Load()
	b.WriteString("surgefront_requests_rejected_total ")
	b.WriteString(strconv.FormatUint(rejected, 10))
	b.WriteString("\n")
	writeHistogram(&b, "surgefront_wait_duration_seconds", "Seconds from enqueue to the admission grant.", r.wait)
	writeHistogram(&b, "surgefront_proxy_request_duration_seconds", "Seconds spent in the proxy handler.", r.proxy)
	b.WriteString("# HELP surgefront_upstream_errors_total Origin requests that failed in the proxy.\n")
	b.WriteString("# TYPE surgefront_upstream_errors_total counter\n")
	b.WriteString("surgefront_upstream_errors_total ")
	b.WriteString(strconv.FormatUint(r.upstream.Load(), 10))
	b.WriteString("\n")
	b.WriteString("# HELP surgefront_redis_operations_total Queue scripts by operation and result.\n")
	b.WriteString("# TYPE surgefront_redis_operations_total counter\n")
	for _, op := range redisOps {
		writeCounter2(&b, "surgefront_redis_operations_total", "op", op, "result", "ok", r.redisOK[op].Load())
		writeCounter2(&b, "surgefront_redis_operations_total", "op", op, "result", "error", r.redisErr[op].Load())
	}
	b.WriteString("# HELP surgefront_admission_validation_total Admission token checks by result.\n")
	b.WriteString("# TYPE surgefront_admission_validation_total counter\n")
	for _, name := range validations {
		writeCounter(&b, "surgefront_admission_validation_total", "result", name, r.validation[name].Load())
	}
	r.mu.Lock()
	ids := make([]string, 0, len(r.queues))
	samples := make(map[string]queueSample, len(r.queues))
	for id, sample := range r.queues {
		ids = append(ids, id)
		samples[id] = sample
	}
	r.mu.Unlock()
	sortStrings(ids)
	b.WriteString("# HELP surgefront_queue_size Waiting sessions last reported for a queue.\n")
	b.WriteString("# TYPE surgefront_queue_size gauge\n")
	b.WriteString("# HELP surgefront_active_sessions Admitted sessions last reported for a queue.\n")
	b.WriteString("# TYPE surgefront_active_sessions gauge\n")
	for _, id := range ids {
		sample := samples[id]
		writeGauge(&b, "surgefront_queue_size", id, sample.waiting)
		writeGauge(&b, "surgefront_active_sessions", id, sample.admitted)
	}
	b.WriteString("# HELP surgefront_queue_series_dropped_total Queue ids omitted after the 256 series limit.\n")
	b.WriteString("# TYPE surgefront_queue_series_dropped_total counter\n")
	b.WriteString("surgefront_queue_series_dropped_total ")
	b.WriteString(strconv.FormatUint(r.queueDrop.Load(), 10))
	b.WriteString("\n")
	b.WriteString("# HELP surgefront_traces_dropped_total Spans dropped because the export buffer was full.\n")
	b.WriteString("# TYPE surgefront_traces_dropped_total counter\n")
	b.WriteString("surgefront_traces_dropped_total ")
	b.WriteString(strconv.FormatUint(r.tracesDrop.Load(), 10))
	b.WriteString("\n")
	return b.String()
}

func writeHistogram(b *strings.Builder, name, help string, h *histogram) {
	b.WriteString("# HELP ")
	b.WriteString(name)
	b.WriteByte(' ')
	b.WriteString(help)
	b.WriteByte('\n')
	b.WriteString("# TYPE ")
	b.WriteString(name)
	b.WriteString(" histogram\n")
	cum, count, sum := h.cumulative()
	for i, bound := range bounds {
		b.WriteString(name)
		b.WriteString("_bucket{le=\"")
		b.WriteString(strconv.FormatFloat(bound, 'f', -1, 64))
		b.WriteString("\"} ")
		b.WriteString(strconv.FormatUint(cum[i], 10))
		b.WriteByte('\n')
	}
	b.WriteString(name)
	b.WriteString("_bucket{le=\"+Inf\"} ")
	b.WriteString(strconv.FormatUint(cum[len(bounds)], 10))
	b.WriteByte('\n')
	b.WriteString(name)
	b.WriteString("_sum ")
	b.WriteString(strconv.FormatFloat(sum, 'f', -1, 64))
	b.WriteByte('\n')
	b.WriteString(name)
	b.WriteString("_count ")
	b.WriteString(strconv.FormatUint(count, 10))
	b.WriteByte('\n')
}

func writeCounter(b *strings.Builder, name, label, value string, n uint64) {
	b.WriteString(name)
	b.WriteByte('{')
	b.WriteString(label)
	b.WriteString("=\"")
	b.WriteString(value)
	b.WriteString("\"} ")
	b.WriteString(strconv.FormatUint(n, 10))
	b.WriteByte('\n')
}

func writeCounter2(b *strings.Builder, name, l1, v1, l2, v2 string, n uint64) {
	b.WriteString(name)
	b.WriteByte('{')
	b.WriteString(l1)
	b.WriteString("=\"")
	b.WriteString(v1)
	b.WriteString("\",")
	b.WriteString(l2)
	b.WriteString("=\"")
	b.WriteString(v2)
	b.WriteString("\"} ")
	b.WriteString(strconv.FormatUint(n, 10))
	b.WriteByte('\n')
}

func writeGauge(b *strings.Builder, name, id string, n int) {
	b.WriteString(name)
	b.WriteString("{queue=\"")
	b.WriteString(id)
	b.WriteString("\"} ")
	b.WriteString(strconv.Itoa(n))
	b.WriteByte('\n')
}

func sortStrings(ids []string) {
	for i := 1; i < len(ids); i++ {
		for j := i; j > 0 && ids[j] < ids[j-1]; j-- {
			ids[j], ids[j-1] = ids[j-1], ids[j]
		}
	}
}
