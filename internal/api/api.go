// Package api serves the Phase 1 HTTP surface.
package api

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/zaheercena/surgefront/internal/health"
	"github.com/zaheercena/surgefront/internal/httpx"
	"github.com/zaheercena/surgefront/internal/logging"
	"github.com/zaheercena/surgefront/internal/middleware"
)

// NewHandler returns the public HTTP handler.
// Health is liveness and does not touch dependencies.
// Ready probes the supplied checkers and fails closed when none are configured.
func NewHandler(logger *slog.Logger, version string, readinessTimeout time.Duration, checkers []health.Checker) http.Handler {
	return middleware.Wrap(logger, NewCore(logger, version, readinessTimeout, checkers))
}

// NewCore is the health and readiness handler without middleware.
// The process wraps it once so a proxy can share that middleware.
func NewCore(logger *slog.Logger, version string, readinessTimeout time.Duration, checkers []health.Checker) http.Handler {
	if readinessTimeout <= 0 {
		readinessTimeout = 2 * time.Second
	}
	return &handler{
		logger:           logger,
		version:          version,
		readinessTimeout: readinessTimeout,
		checkers:         checkers,
	}
}

type handler struct {
	logger           *slog.Logger
	version          string
	readinessTimeout time.Duration
	checkers         []health.Checker
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/api/v1/health":
		if !methodAllowed(w, r, http.MethodGet) {
			return
		}
		h.health(w, r)
	case "/api/v1/ready":
		if !methodAllowed(w, r, http.MethodGet) {
			return
		}
		h.ready(w, r)
	default:
		httpx.WriteError(w, http.StatusNotFound, "not_found", "not found")
	}
}

func (h *handler) health(w http.ResponseWriter, _ *http.Request) {
	httpx.WriteJSON(w, http.StatusOK, map[string]string{
		"status":  "ok",
		"version": h.version,
	})
}

func (h *handler) ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), h.readinessTimeout)
	defer cancel()
	report := health.Run(ctx, h.checkers)
	body := readyBody{Status: "ready", Checks: make([]checkBody, 0, len(report.Checks))}
	if !report.Ready {
		body.Status = "not_ready"
	}
	for _, check := range report.Checks {
		status := "ok"
		if !check.OK {
			status = "unavailable"
			if h.logger != nil && check.Err != nil {
				h.logger.WarnContext(r.Context(), "readiness check failed",
					"check", check.Name,
					"error", logging.Redact(check.Err.Error()),
				)
			}
		}
		body.Checks = append(body.Checks, checkBody{Name: check.Name, Status: status})
	}
	status := http.StatusOK
	if !report.Ready {
		status = http.StatusServiceUnavailable
	}
	httpx.WriteJSON(w, status, body)
}

type readyBody struct {
	Status string      `json:"status"`
	Checks []checkBody `json:"checks"`
}

type checkBody struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

func methodAllowed(w http.ResponseWriter, r *http.Request, allowed string) bool {
	if r.Method == allowed || r.Method == http.MethodHead {
		return true
	}
	w.Header().Set("Allow", allowed+", HEAD")
	httpx.WriteError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
	return false
}
