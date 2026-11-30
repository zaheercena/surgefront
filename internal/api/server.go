package api

import (
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/zaheercena/surgefront/internal/control"
	"github.com/zaheercena/surgefront/internal/health"
	"github.com/zaheercena/surgefront/internal/httpx"
)

// NewServer is the versioned API, including health, readiness, and the control plane.
func NewServer(logger *slog.Logger, version string, readinessTimeout time.Duration, checkers []health.Checker, svc *control.Service) http.Handler {
	core, ok := NewCore(logger, version, readinessTimeout, checkers).(*handler)
	if !ok {
		core = &handler{logger: logger, version: version, readinessTimeout: readinessTimeout, checkers: checkers}
	}
	return &controlServer{core: core, svc: svc, log: logger}
}

// Dispatch sends /api/ requests to the API and every other path to the proxy.
func Dispatch(apiHandler, proxy http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			if apiHandler != nil {
				apiHandler.ServeHTTP(w, r)
				return
			}
		}
		if proxy != nil {
			proxy.ServeHTTP(w, r)
			return
		}
		httpx.WriteError(w, http.StatusNotFound, "not_found", "not found")
	})
}
