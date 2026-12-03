package api

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"strings"

	apidoc "github.com/zaheercena/surgefront/api"
	"github.com/zaheercena/surgefront/internal/control"
	"github.com/zaheercena/surgefront/internal/httpx"
	"github.com/zaheercena/surgefront/internal/logging"
	"github.com/zaheercena/surgefront/internal/observability"
)

type controlServer struct {
	core           *handler
	svc            *control.Service
	log            *slog.Logger
	admissionToken string
	admission      AdmissionLimits
}

type endpoint struct {
	method string
	segs   []string
	scope  string
	fn     func(*controlServer, http.ResponseWriter, *http.Request, control.Principal, map[string]string)
}

func (s *controlServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api/v1/health" || r.URL.Path == "/api/v1/ready" {
		s.core.ServeHTTP(w, r)
		return
	}
	if r.URL.Path == "/api/v1/metrics" {
		observability.ServeHTTP(w, r)
		return
	}
	if s.serveAdmission(w, r) {
		return
	}
	if r.URL.Path == "/api/v1/openapi.yaml" {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			httpx.WriteError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
			return
		}
		w.Header().Set("Content-Type", "application/yaml")
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			_, _ = w.Write(apidoc.OpenAPI)
		}
		return
	}
	parts := splitPath(r.URL.Path)
	method := r.Method
	if method == http.MethodHead {
		method = http.MethodGet
	}
	var allowed []string
	for _, ep := range controlEndpoints {
		params, ok := matchPath(ep.segs, parts)
		if !ok {
			continue
		}
		allowed = append(allowed, ep.method)
		if ep.method != method {
			continue
		}
		s.call(w, r, ep, params)
		return
	}
	if len(allowed) > 0 {
		allow := strings.Join(allowed, ", ")
		for _, method := range allowed {
			if method == http.MethodGet {
				allow += ", HEAD"
				break
			}
		}
		w.Header().Set("Allow", allow)
		httpx.WriteError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return
	}
	httpx.WriteError(w, http.StatusNotFound, "not_found", "not found")
}

func (s *controlServer) call(w http.ResponseWriter, r *http.Request, ep endpoint, params map[string]string) {
	if s.svc == nil {
		httpx.WriteError(w, http.StatusServiceUnavailable, "unavailable", "admission unavailable")
		return
	}
	principal, err := s.svc.Authenticate(r.Context(), r.Header.Get("Authorization"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.svc.Allow(r.Context(), principal.KeyID); err != nil {
		s.fail(w, r, err)
		return
	}
	if ep.scope != "" && !principal.Allows(ep.scope) {
		httpx.WriteError(w, http.StatusForbidden, "forbidden", "forbidden")
		return
	}
	ep.fn(s, w, r, principal, params)
}

func (s *controlServer) fail(w http.ResponseWriter, r *http.Request, err error) {
	var limited control.RateError
	if errors.As(err, &limited) {
		w.Header().Set("Retry-After", strconv.Itoa(limited.RetryAfter))
	}
	if errors.Is(err, control.ErrUnauthorized) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="surgefront"`)
	}
	status, code, msg, ok := control.Classify(err)
	if !ok {
		if s.log != nil {
			s.log.ErrorContext(r.Context(), "api request failed", "error", logging.Redact(err.Error()))
		}
		httpx.WriteError(w, http.StatusServiceUnavailable, "unavailable", "admission unavailable")
		return
	}
	httpx.WriteError(w, status, code, msg)
}

func (s *controlServer) finish(w http.ResponseWriter, r *http.Request, res control.Result, err error) {
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if res.Status == http.StatusNoContent {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if len(res.Raw) > 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(res.Status)
		_, _ = w.Write(res.Raw)
		if res.Raw[len(res.Raw)-1] != '\n' {
			_, _ = w.Write([]byte("\n"))
		}
		return
	}
	httpx.WriteJSON(w, res.Status, res.Body)
}

func (s *controlServer) done(w http.ResponseWriter, r *http.Request, err error) {
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *controlServer) body(w http.ResponseWriter, r *http.Request) ([]byte, string, string, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
	payload, err := io.ReadAll(r.Body)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid", "request body is invalid")
		return nil, "", "", false
	}
	if len(strings.TrimSpace(string(payload))) > 0 {
		media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if media != "application/json" {
			httpx.WriteError(w, http.StatusUnsupportedMediaType, "unsupported_media", "content type must be application/json")
			return nil, "", "", false
		}
	}
	idem := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	sum := sha256.Sum256([]byte(r.Method + "\n" + r.URL.Path + "\n"))
	sum = sha256.Sum256(append(sum[:], payload...))
	return payload, idem, hex.EncodeToString(sum[:]), true
}

func (s *controlServer) limit(w http.ResponseWriter, r *http.Request) (int, bool) {
	raw := r.URL.Query().Get("limit")
	if raw == "" {
		return 50, true
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > 100 {
		httpx.WriteError(w, http.StatusBadRequest, "invalid", "limit must be between 1 and 100")
		return 0, false
	}
	return n, true
}

func splitPath(path string) []string {
	path = strings.Trim(path, "/")
	if path == "" {
		return nil
	}
	parts := strings.Split(path, "/")
	for _, part := range parts {
		if part == "" {
			return nil
		}
	}
	return parts
}

func matchPath(pattern, parts []string) (map[string]string, bool) {
	if len(pattern) != len(parts) {
		return nil, false
	}
	params := map[string]string{}
	for i := range pattern {
		if strings.HasPrefix(pattern[i], "{") && strings.HasSuffix(pattern[i], "}") {
			params[pattern[i][1:len(pattern[i])-1]] = parts[i]
			continue
		}
		if pattern[i] != parts[i] {
			return nil, false
		}
	}
	return params, true
}

func (s *controlServer) post(w http.ResponseWriter, r *http.Request, fn func([]byte, string, string) (control.Result, error)) {
	body, idem, hash, ok := s.body(w, r)
	if !ok {
		return
	}
	res, err := fn(body, idem, hash)
	s.finish(w, r, res, err)
}

var controlEndpoints = []endpoint{
	{http.MethodGet, []string{"api", "v1", "principal"}, "", func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, _ map[string]string) {
		res, err := s.svc.Describe(r.Context(), p)
		s.finish(w, r, res, err)
	}},
	{http.MethodGet, []string{"api", "v1", "queues"}, control.ScopeRead, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, _ map[string]string) {
		res, err := s.svc.ListQueues(r.Context(), p)
		s.finish(w, r, res, err)
	}},
	{http.MethodGet, []string{"api", "v1", "members"}, control.ScopeRead, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, _ map[string]string) {
		res, err := s.svc.ListMembers(r.Context(), p)
		s.finish(w, r, res, err)
	}},
	{http.MethodPost, []string{"api", "v1", "members"}, control.ScopeWrite, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, _ map[string]string) {
		s.post(w, r, func(body []byte, idem, hash string) (control.Result, error) {
			return s.svc.CreateMember(r.Context(), p, idem, hash, body)
		})
	}},
	{http.MethodPut, []string{"api", "v1", "members", "{id}"}, control.ScopeWrite, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, params map[string]string) {
		body, _, _, ok := s.body(w, r)
		if !ok {
			return
		}
		res, err := s.svc.UpdateMember(r.Context(), p, params["id"], body)
		s.finish(w, r, res, err)
	}},
	{http.MethodDelete, []string{"api", "v1", "members", "{id}"}, control.ScopeWrite, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, params map[string]string) {
		s.done(w, r, s.svc.DeleteMember(r.Context(), p, params["id"]))
	}},
	{http.MethodGet, []string{"api", "v1", "upstreams"}, control.ScopeRead, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, _ map[string]string) {
		limit, ok := s.limit(w, r)
		if !ok {
			return
		}
		res, err := s.svc.ListUpstreams(r.Context(), p, r.URL.Query().Get("name"), limit, r.URL.Query().Get("cursor"))
		s.finish(w, r, res, err)
	}},
	{http.MethodPost, []string{"api", "v1", "upstreams"}, control.ScopeWrite, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, _ map[string]string) {
		s.post(w, r, func(body []byte, idem, hash string) (control.Result, error) {
			return s.svc.CreateUpstream(r.Context(), p, idem, hash, body)
		})
	}},
	{http.MethodGet, []string{"api", "v1", "upstreams", "{id}"}, control.ScopeRead, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, params map[string]string) {
		item, err := s.svc.GetUpstream(r.Context(), p, params["id"])
		s.finish(w, r, control.Result{Status: http.StatusOK, Body: item}, err)
	}},
	{http.MethodPut, []string{"api", "v1", "upstreams", "{id}"}, control.ScopeWrite, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, params map[string]string) {
		body, _, _, ok := s.body(w, r)
		if !ok {
			return
		}
		res, err := s.svc.UpdateUpstream(r.Context(), p, params["id"], body)
		s.finish(w, r, res, err)
	}},
	{http.MethodDelete, []string{"api", "v1", "upstreams", "{id}"}, control.ScopeWrite, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, params map[string]string) {
		s.done(w, r, s.svc.DeleteUpstream(r.Context(), p, params["id"]))
	}},
	{http.MethodGet, []string{"api", "v1", "domains"}, control.ScopeRead, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, _ map[string]string) {
		limit, ok := s.limit(w, r)
		if !ok {
			return
		}
		res, err := s.svc.ListDomains(r.Context(), p, r.URL.Query().Get("host"), limit, r.URL.Query().Get("cursor"))
		s.finish(w, r, res, err)
	}},
	{http.MethodPost, []string{"api", "v1", "domains"}, control.ScopeWrite, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, _ map[string]string) {
		s.post(w, r, func(body []byte, idem, hash string) (control.Result, error) {
			return s.svc.CreateDomain(r.Context(), p, idem, hash, body)
		})
	}},
	{http.MethodGet, []string{"api", "v1", "domains", "{id}"}, control.ScopeRead, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, params map[string]string) {
		item, err := s.svc.GetDomain(r.Context(), p, params["id"])
		s.finish(w, r, control.Result{Status: http.StatusOK, Body: item}, err)
	}},
	{http.MethodPut, []string{"api", "v1", "domains", "{id}"}, control.ScopeWrite, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, params map[string]string) {
		body, _, _, ok := s.body(w, r)
		if !ok {
			return
		}
		res, err := s.svc.UpdateDomain(r.Context(), p, params["id"], body)
		s.finish(w, r, res, err)
	}},
	{http.MethodDelete, []string{"api", "v1", "domains", "{id}"}, control.ScopeWrite, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, params map[string]string) {
		s.done(w, r, s.svc.DeleteDomain(r.Context(), p, params["id"]))
	}},
	{http.MethodGet, []string{"api", "v1", "domains", "{id}", "routes"}, control.ScopeRead, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, params map[string]string) {
		res, err := s.svc.ListRoutes(r.Context(), p, params["id"])
		s.finish(w, r, res, err)
	}},
	{http.MethodPost, []string{"api", "v1", "domains", "{id}", "routes"}, control.ScopeWrite, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, params map[string]string) {
		s.post(w, r, func(body []byte, idem, hash string) (control.Result, error) {
			return s.svc.CreateRoute(r.Context(), p, params["id"], idem, hash, body)
		})
	}},
	{http.MethodPut, []string{"api", "v1", "domains", "{id}", "routes", "{routeID}"}, control.ScopeWrite, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, params map[string]string) {
		body, _, _, ok := s.body(w, r)
		if !ok {
			return
		}
		res, err := s.svc.UpdateRoute(r.Context(), p, params["id"], params["routeID"], body)
		s.finish(w, r, res, err)
	}},
	{http.MethodDelete, []string{"api", "v1", "domains", "{id}", "routes", "{routeID}"}, control.ScopeWrite, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, params map[string]string) {
		s.done(w, r, s.svc.DeleteRoute(r.Context(), p, params["id"], params["routeID"]))
	}},
	{http.MethodGet, []string{"api", "v1", "policies"}, control.ScopeRead, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, _ map[string]string) {
		limit, ok := s.limit(w, r)
		if !ok {
			return
		}
		res, err := s.svc.ListPolicies(r.Context(), p, r.URL.Query().Get("name"), limit, r.URL.Query().Get("cursor"))
		s.finish(w, r, res, err)
	}},
	{http.MethodPost, []string{"api", "v1", "policies"}, control.ScopeWrite, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, _ map[string]string) {
		s.post(w, r, func(body []byte, idem, hash string) (control.Result, error) {
			return s.svc.CreatePolicy(r.Context(), p, idem, hash, body)
		})
	}},
	{http.MethodGet, []string{"api", "v1", "policies", "{id}"}, control.ScopeRead, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, params map[string]string) {
		item, err := s.svc.GetPolicy(r.Context(), p, params["id"])
		s.finish(w, r, control.Result{Status: http.StatusOK, Body: item}, err)
	}},
	{http.MethodPut, []string{"api", "v1", "policies", "{id}"}, control.ScopeWrite, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, params map[string]string) {
		body, _, _, ok := s.body(w, r)
		if !ok {
			return
		}
		res, err := s.svc.UpdatePolicy(r.Context(), p, params["id"], body)
		s.finish(w, r, res, err)
	}},
	{http.MethodDelete, []string{"api", "v1", "policies", "{id}"}, control.ScopeWrite, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, params map[string]string) {
		s.done(w, r, s.svc.DeletePolicy(r.Context(), p, params["id"]))
	}},
	{http.MethodGet, []string{"api", "v1", "campaigns"}, control.ScopeRead, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, _ map[string]string) {
		limit, ok := s.limit(w, r)
		if !ok {
			return
		}
		res, err := s.svc.ListCampaigns(r.Context(), p, r.URL.Query().Get("status"), limit, r.URL.Query().Get("cursor"))
		s.finish(w, r, res, err)
	}},
	{http.MethodPost, []string{"api", "v1", "campaigns"}, control.ScopeWrite, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, _ map[string]string) {
		s.post(w, r, func(body []byte, idem, hash string) (control.Result, error) {
			return s.svc.CreateCampaign(r.Context(), p, idem, hash, body)
		})
	}},
	{http.MethodGet, []string{"api", "v1", "campaigns", "{id}"}, control.ScopeRead, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, params map[string]string) {
		item, err := s.svc.GetCampaign(r.Context(), p, params["id"])
		s.finish(w, r, control.Result{Status: http.StatusOK, Body: item}, err)
	}},
	{http.MethodPut, []string{"api", "v1", "campaigns", "{id}"}, control.ScopeWrite, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, params map[string]string) {
		body, _, _, ok := s.body(w, r)
		if !ok {
			return
		}
		res, err := s.svc.UpdateCampaign(r.Context(), p, params["id"], body)
		s.finish(w, r, res, err)
	}},
	{http.MethodDelete, []string{"api", "v1", "campaigns", "{id}"}, control.ScopeWrite, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, params map[string]string) {
		s.done(w, r, s.svc.DeleteCampaign(r.Context(), p, params["id"]))
	}},
	{http.MethodPost, []string{"api", "v1", "campaigns", "{id}", "activate"}, control.ScopeWrite, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, params map[string]string) {
		s.post(w, r, func(_ []byte, idem, hash string) (control.Result, error) {
			return s.svc.SetCampaignStatus(r.Context(), p, params["id"], "active", idem, hash)
		})
	}},
	{http.MethodPost, []string{"api", "v1", "campaigns", "{id}", "deactivate"}, control.ScopeWrite, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, params map[string]string) {
		s.post(w, r, func(_ []byte, idem, hash string) (control.Result, error) {
			return s.svc.SetCampaignStatus(r.Context(), p, params["id"], "inactive", idem, hash)
		})
	}},
	{http.MethodPost, []string{"api", "v1", "campaigns", "{id}", "policies"}, control.ScopeWrite, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, params map[string]string) {
		s.post(w, r, func(body []byte, idem, hash string) (control.Result, error) {
			return s.svc.CreateTarget(r.Context(), p, params["id"], idem, hash, body)
		})
	}},
	{http.MethodDelete, []string{"api", "v1", "campaigns", "{id}", "policies", "{targetID}"}, control.ScopeWrite, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, params map[string]string) {
		s.done(w, r, s.svc.DeleteTarget(r.Context(), p, params["id"], params["targetID"]))
	}},
	{http.MethodGet, []string{"api", "v1", "campaigns", "{id}", "activity"}, control.ScopeRead, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, params map[string]string) {
		res, err := s.svc.Activity(r.Context(), p, params["id"])
		s.finish(w, r, res, err)
	}},
	{http.MethodGet, []string{"api", "v1", "api-keys"}, control.ScopeKeys, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, _ map[string]string) {
		limit, ok := s.limit(w, r)
		if !ok {
			return
		}
		res, err := s.svc.ListAPIKeys(r.Context(), p, limit, r.URL.Query().Get("cursor"))
		s.finish(w, r, res, err)
	}},
	{http.MethodPost, []string{"api", "v1", "api-keys"}, control.ScopeKeys, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, _ map[string]string) {
		s.post(w, r, func(body []byte, idem, hash string) (control.Result, error) {
			return s.svc.CreateAPIKey(r.Context(), p, idem, hash, body)
		})
	}},
	{http.MethodDelete, []string{"api", "v1", "api-keys", "{id}"}, control.ScopeKeys, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, params map[string]string) {
		s.done(w, r, s.svc.RevokeAPIKey(r.Context(), p, params["id"]))
	}},
	{http.MethodGet, []string{"api", "v1", "audit-logs"}, control.ScopeRead, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, _ map[string]string) {
		limit, ok := s.limit(w, r)
		if !ok {
			return
		}
		res, err := s.svc.ListAudit(r.Context(), p, limit, r.URL.Query().Get("cursor"))
		s.finish(w, r, res, err)
	}},
	{http.MethodPost, []string{"api", "v1", "queue", "join"}, control.ScopeAdmit, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, _ map[string]string) {
		body, _, _, ok := s.body(w, r)
		if !ok {
			return
		}
		res, err := s.svc.Join(r.Context(), p, body)
		s.finish(w, r, res, err)
	}},
	{http.MethodGet, []string{"api", "v1", "queue", "status", "{sessionID}"}, control.ScopeAdmit, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, params map[string]string) {
		res, err := s.svc.QueueStatus(r.Context(), p, r.URL.Query().Get("policy_id"), params["sessionID"])
		s.finish(w, r, res, err)
	}},
	{http.MethodPost, []string{"api", "v1", "queue", "leave"}, control.ScopeAdmit, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, _ map[string]string) {
		body, _, _, ok := s.body(w, r)
		if !ok {
			return
		}
		res, err := s.svc.Leave(r.Context(), p, body)
		s.finish(w, r, res, err)
	}},
	{http.MethodPost, []string{"api", "v1", "admission", "validate"}, control.ScopeAdmit, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, _ map[string]string) {
		body, _, _, ok := s.body(w, r)
		if !ok {
			return
		}
		res, err := s.svc.Validate(r.Context(), p, body, true)
		s.finish(w, r, res, err)
	}},
	{http.MethodGet, []string{"api", "v1", "admission", "status"}, control.ScopeAdmit, func(s *controlServer, w http.ResponseWriter, r *http.Request, p control.Principal, _ map[string]string) {
		res, err := s.svc.QueueStatus(r.Context(), p, r.URL.Query().Get("policy_id"), r.URL.Query().Get("session_id"))
		s.finish(w, r, res, err)
	}},
}
