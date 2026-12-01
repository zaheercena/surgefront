// Package surgefront is a client for the SurgeFront control and admission API.
//
// The reverse proxy does not require this package. A waiting room in the browser
// talks to the proxy directly. Use the client when a program should join a queue,
// poll a session, or call the control API with an API key.
package surgefront

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const maxBody = 1 << 20

// Client calls one SurgeFront origin.
type Client struct {
	baseURL string
	apiKey  string
	http    *http.Client
}

// New builds a client. baseURL is an http or https origin with no userinfo,
// query, or fragment. apiKey is the bearer token. Health and readiness do not
// send it. An empty key is allowed for those two calls and fails closed on
// every authenticated call.
func New(baseURL, apiKey string) (*Client, error) {
	parsed, err := url.Parse(strings.TrimRight(strings.TrimSpace(baseURL), "/"))
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Path != "" && parsed.Path != "/") {
		return nil, errors.New("base URL must be an http or https origin without userinfo, query, or fragment")
	}
	return &Client{
		baseURL: parsed.String(),
		apiKey:  strings.TrimSpace(apiKey),
		http: &http.Client{
			Timeout: 10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

// APIError is a non-2xx JSON response from the API.
type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string {
	if e.Code == "" {
		return fmt.Sprintf("surgefront api: status %d", e.Status)
	}
	return fmt.Sprintf("surgefront api: status %d %s: %s", e.Status, e.Code, e.Message)
}

// Health is the liveness document.
type Health struct {
	Status  string `json:"status"`
	Version string `json:"version"`
}

// Check is one readiness dependency.
type Check struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

// Ready is the readiness document. Status is "ready" or "not_ready".
type Ready struct {
	Status string  `json:"status"`
	Checks []Check `json:"checks"`
}

// Principal is the authenticated key. The secret is not included.
type Principal struct {
	KeyID          string   `json:"key_id"`
	OrganizationID string   `json:"organization_id"`
	Name           string   `json:"name"`
	Prefix         string   `json:"prefix"`
	Scopes         []string `json:"scopes"`
}

// JoinRequest selects a stored policy by host, path, and method.
type JoinRequest struct {
	Host      string `json:"host"`
	Path      string `json:"path,omitempty"`
	Method    string `json:"method,omitempty"`
	SessionID string `json:"session_id,omitempty"`
	Priority  *int   `json:"priority,omitempty"`
}

// Admission is a join, status, leave, or validate result.
// Token is a credential. Callers should not log it.
type Admission struct {
	Decision      string     `json:"decision"`
	PolicyID      string     `json:"policy_id,omitempty"`
	CampaignID    string     `json:"campaign_id,omitempty"`
	SessionID     string     `json:"session_id,omitempty"`
	Token         string     `json:"token,omitempty"`
	ExpiresAt     *time.Time `json:"expires_at,omitempty"`
	State         string     `json:"state,omitempty"`
	Position      int        `json:"position,omitempty"`
	WaitingAhead  int        `json:"waiting_ahead,omitempty"`
	EstimateKnown bool       `json:"estimate_known,omitempty"`
	EstimatedWait int64      `json:"estimated_wait_ms,omitempty"`
	Waiting       int        `json:"waiting,omitempty"`
	Admitted      int        `json:"admitted,omitempty"`
	HTTPStatus    int        `json:"-"`
}

// LeaveRequest identifies the session to remove.
type LeaveRequest struct {
	PolicyID  string `json:"policy_id"`
	SessionID string `json:"session_id"`
}

// Health calls GET /api/v1/health without the API key.
func (c *Client) Health(ctx context.Context) (Health, error) {
	var out Health
	_, err := c.do(ctx, http.MethodGet, "/api/v1/health", false, nil, &out)
	return out, err
}

// Ready calls GET /api/v1/ready without the API key.
// A 503 with a not_ready document returns that document and an APIError.
func (c *Client) Ready(ctx context.Context) (Ready, error) {
	status, body, err := c.roundTrip(ctx, http.MethodGet, "/api/v1/ready", false, nil)
	if err != nil && status == 0 {
		return Ready{}, err
	}
	var out Ready
	if len(body) > 0 {
		if decErr := json.Unmarshal(body, &out); decErr != nil {
			return Ready{}, fmt.Errorf("decode response: %w", decErr)
		}
	}
	if status == http.StatusServiceUnavailable && out.Status != "" {
		return out, &APIError{Status: status, Code: out.Status, Message: "not ready"}
	}
	return out, err
}

// Principal calls GET /api/v1/principal.
func (c *Client) Principal(ctx context.Context) (Principal, error) {
	var out Principal
	_, err := c.do(ctx, http.MethodGet, "/api/v1/principal", true, nil, &out)
	return out, err
}

// Join calls POST /api/v1/queue/join.
// HTTP 200 and 202 are returned as Admission. Rejected and unavailable responses are APIError.
func (c *Client) Join(ctx context.Context, request JoinRequest) (Admission, error) {
	var out Admission
	status, err := c.do(ctx, http.MethodPost, "/api/v1/queue/join", true, request, &out)
	out.HTTPStatus = status
	return out, err
}

// QueueStatus calls GET /api/v1/queue/status/{sessionID}. The session id is a bearer for that queue.
func (c *Client) QueueStatus(ctx context.Context, policyID, sessionID string) (Admission, error) {
	path := "/api/v1/queue/status/" + url.PathEscape(sessionID) + "?policy_id=" + url.QueryEscape(policyID)
	var out Admission
	status, err := c.do(ctx, http.MethodGet, path, true, nil, &out)
	out.HTTPStatus = status
	return out, err
}

// Leave calls POST /api/v1/queue/leave.
func (c *Client) Leave(ctx context.Context, request LeaveRequest) (Admission, error) {
	var out Admission
	status, err := c.do(ctx, http.MethodPost, "/api/v1/queue/leave", true, request, &out)
	out.HTTPStatus = status
	return out, err
}

// Validate calls POST /api/v1/admission/validate.
// A single-use token is consumed by a successful validation.
func (c *Client) Validate(ctx context.Context, token string) (Admission, error) {
	var out Admission
	status, err := c.do(ctx, http.MethodPost, "/api/v1/admission/validate", true, map[string]string{"token": token}, &out)
	out.HTTPStatus = status
	return out, err
}

// Do sends one API request. path starts with / and may include a query.
// Authenticated calls send the API key. A 4xx or 5xx response is an *APIError.
// The body is limited to 1 MiB.
func (c *Client) Do(ctx context.Context, method, path string, request any) (int, []byte, error) {
	return c.roundTrip(ctx, method, path, true, request)
}

func (c *Client) do(ctx context.Context, method, path string, auth bool, request, dest any) (int, error) {
	status, body, err := c.roundTrip(ctx, method, path, auth, request)
	if err != nil {
		return status, err
	}
	if dest != nil && len(body) > 0 {
		if err := json.Unmarshal(body, dest); err != nil {
			return status, fmt.Errorf("decode response: %w", err)
		}
	}
	return status, nil
}

func (c *Client) roundTrip(ctx context.Context, method, path string, auth bool, request any) (int, []byte, error) {
	if c == nil || c.http == nil {
		return 0, nil, errors.New("nil client")
	}
	if !strings.HasPrefix(path, "/") {
		return 0, nil, errors.New("path must start with /")
	}
	var payload io.Reader
	if request != nil {
		raw, err := json.Marshal(request)
		if err != nil {
			return 0, nil, err
		}
		payload = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, payload)
	if err != nil {
		return 0, nil, err
	}
	if request != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	if auth {
		if c.apiKey == "" {
			return 0, nil, errors.New("api key is required")
		}
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	if len(body) > maxBody {
		return resp.StatusCode, nil, errors.New("response exceeds 1 MiB")
	}
	if resp.StatusCode >= 400 {
		return resp.StatusCode, body, apiError(resp.StatusCode, body)
	}
	return resp.StatusCode, body, nil
}

func apiError(status int, body []byte) error {
	var parsed struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil || parsed.Error.Code == "" {
		return &APIError{Status: status, Code: "http_error", Message: "request failed"}
	}
	return &APIError{Status: status, Code: parsed.Error.Code, Message: parsed.Error.Message}
}
