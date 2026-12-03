package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/zaheercena/surgefront/internal/httpx"
	"github.com/zaheercena/surgefront/internal/proxy"
	"github.com/zaheercena/surgefront/internal/queue"
)

// AdmissionLimits reads and changes the live visitor cap for a proxy queue.
type AdmissionLimits interface {
	AdmissionLimit(name string) (int, error)
	SetAdmissionLimit(ctx context.Context, name string, max int) error
}

// EnableAdmission publishes the visitor-cap routes.
// An empty token leaves the routes unregistered.
func EnableAdmission(handler http.Handler, token string, limits AdmissionLimits) {
	server, ok := handler.(*controlServer)
	if !ok || token == "" || limits == nil {
		return
	}
	server.admissionToken = token
	server.admission = limits
}

func (s *controlServer) serveAdmission(w http.ResponseWriter, r *http.Request) bool {
	const prefix = "/api/v1/proxy/queues/"
	if !strings.HasPrefix(r.URL.Path, prefix) {
		return false
	}
	if s.admissionToken == "" || s.admission == nil {
		httpx.WriteError(w, http.StatusNotFound, "not_found", "not found")
		return true
	}
	name := strings.TrimPrefix(r.URL.Path, prefix)
	if name == "" || strings.Contains(name, "/") {
		httpx.WriteError(w, http.StatusNotFound, "not_found", "not found")
		return true
	}
	if !admissionAuthorized(s.admissionToken, r.Header.Get("Authorization")) {
		w.Header().Set("WWW-Authenticate", "Bearer")
		httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "unauthorized")
		return true
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		limit, err := s.admission.AdmissionLimit(name)
		if err != nil {
			writeAdmissionError(w, err)
			return true
		}
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusOK)
			return true
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"queue": name, "max_admitted": limit})
	case http.MethodPut:
		var body struct {
			MaxAdmitted int `json:"max_admitted"`
		}
		dec := json.NewDecoder(io.LimitReader(r.Body, 1<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_body", "invalid body")
			return true
		}
		if err := s.admission.SetAdmissionLimit(r.Context(), name, body.MaxAdmitted); err != nil {
			writeAdmissionError(w, err)
			return true
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"queue": name, "max_admitted": body.MaxAdmitted})
	default:
		w.Header().Set("Allow", "GET, HEAD, PUT")
		httpx.WriteError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
	}
	return true
}

func writeAdmissionError(w http.ResponseWriter, err error) {
	if errors.Is(err, proxy.ErrUnknownQueue) {
		httpx.WriteError(w, http.StatusNotFound, "not_found", "not found")
		return
	}
	if errors.Is(err, queue.ErrInvalid) {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_limit", "max_admitted must be between 1 and 1000000")
		return
	}
	httpx.WriteError(w, http.StatusServiceUnavailable, "unavailable", "admission limit was not saved")
}

func admissionAuthorized(want, header string) bool {
	scheme, token, ok := strings.Cut(header, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return false
	}
	sum := sha256.Sum256([]byte(want))
	other := sha256.Sum256([]byte(strings.TrimSpace(token)))
	return subtle.ConstantTimeCompare(sum[:], other[:]) == 1
}
