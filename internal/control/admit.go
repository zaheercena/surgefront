package control

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/zaheercena/surgefront/internal/admission"
	"github.com/zaheercena/surgefront/internal/logging"
	"github.com/zaheercena/surgefront/internal/observability"
	"github.com/zaheercena/surgefront/internal/queue"
)

type joinBody struct {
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
	QueueWaiting  int        `json:"waiting,omitempty"`
	QueueAdmitted int        `json:"admitted,omitempty"`
}

// Join evaluates the stored policy for a host and path and admits or queues the caller.
func (s *Service) Join(ctx context.Context, p Principal, body []byte) (Result, error) {
	var in struct {
		Host      string `json:"host"`
		Path      string `json:"path"`
		Method    string `json:"method"`
		SessionID string `json:"session_id"`
		Priority  *int   `json:"priority"`
	}
	if err := decodeJSON(body, &in); err != nil {
		return Result{}, err
	}
	host, err := normalizeHost(in.Host)
	if err != nil {
		return Result{}, err
	}
	if in.Path == "" {
		in.Path = "/"
	}
	path, err := normalizeRoutePath(in.Path)
	if err != nil {
		return Result{}, err
	}
	method := in.Method
	if method == "" {
		method = "GET"
	}
	policy, campaignID, match, pattern, err := s.resolve(ctx, p.OrgID, host, path, method, time.Now())
	if err != nil {
		return Result{}, err
	}
	switch policy.Action {
	case "bypass":
		observability.Request("bypass")
		return Result{Status: 200, Body: joinBody{Decision: "bypass", PolicyID: policy.ID, CampaignID: campaignID}}, nil
	case "reject":
		observability.Request("rejected")
		return Result{}, rejected
	case "queue":
		return s.enqueue(ctx, policy, campaignID, match, pattern, host, in.SessionID, in.Priority)
	default:
		return Result{}, rejected
	}
}

var rejected = codedError{status: 403, code: "rejected", msg: "rejected"}

func (s *Service) enqueue(ctx context.Context, policy Policy, campaignID, match, pattern, host, sessionID string, priority *int) (Result, error) {
	if !s.keys.CanSign() {
		return Result{}, errors.New("admission signing key is not configured")
	}
	level := policy.Queue.Priority
	if priority != nil {
		level = *priority
	}
	if policy.Queue.Discipline == "fifo" && level != 0 {
		return Result{}, invalid("fifo priority must be 0")
	}
	if level < 0 || level > policy.Queue.MaxPriority {
		return Result{}, invalid("priority is outside the policy maximum")
	}
	spec := queue.Spec{
		ID:              policy.ID,
		Discipline:      queue.Discipline(policy.Queue.Discipline),
		Capacity:        policy.Queue.Capacity,
		AdmissionCount:  policy.Queue.AdmissionCount,
		AdmissionWindow: policy.window,
		MaxAdmitted:     policy.Queue.MaxAdmitted,
		SessionTTL:      policy.sessionTTL,
		AdmissionTTL:    policy.admissionTTL,
		MaxPriority:     policy.Queue.MaxPriority,
		Enabled:         policy.Enabled,
	}
	qctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := s.engine.Configure(qctx, spec); err != nil {
		return s.queueFailure(policy, campaignID, err)
	}
	sid := sessionID
	var err error
	if sid == "" {
		sid, err = queue.NewSessionID()
		if err != nil {
			return Result{}, err
		}
	}
	sess, err := s.engine.Join(qctx, policy.ID, sid, level)
	if errors.Is(err, queue.ErrInactive) {
		sid, err = queue.NewSessionID()
		if err == nil {
			sess, err = s.engine.Join(qctx, policy.ID, sid, level)
		}
	}
	if err != nil {
		return s.queueFailure(policy, campaignID, err)
	}
	if sess.State != queue.StateAdmitted {
		if _, admitErr := s.engine.Admit(qctx, policy.ID, 1); admitErr != nil && !errors.Is(admitErr, queue.ErrClosed) && !errors.Is(admitErr, queue.ErrExpired) {
			return s.queueFailure(policy, campaignID, admitErr)
		}
		sess, err = s.engine.Status(qctx, policy.ID, sid)
		if err != nil {
			return s.queueFailure(policy, campaignID, err)
		}
	}
	body := sessionBody(policy.ID, campaignID, sess)
	if sess.State != queue.StateAdmitted {
		observability.Request("queued")
		body.Decision = "queued"
		return Result{Status: 202, Body: body}, nil
	}
	token, _, err := s.issue(policy, campaignID, host, pattern, match, sid)
	if err != nil {
		return Result{}, err
	}
	observability.Request("admitted")
	body.Decision = "admitted"
	body.Token = token
	if !sess.ExpiresAt.IsZero() {
		exp := sess.ExpiresAt.UTC()
		body.ExpiresAt = &exp
	}
	return Result{Status: 200, Body: body}, nil
}

func (s *Service) issue(policy Policy, campaignID, host, pattern, match, sid string) (string, string, error) {
	jti, err := queue.NewSessionID()
	if err != nil {
		return "", "", err
	}
	campaign := campaignID
	if campaign == "" {
		campaign = policy.Name
	}
	token, err := s.keys.Sign(admission.Claims{
		ID:       jti,
		Session:  sid,
		Queue:    policy.ID,
		Host:     host,
		Route:    pattern,
		Match:    match,
		Campaign: campaign,
	}, time.Now(), policy.tokenTTL)
	if err != nil {
		return "", "", err
	}
	return token, jti, nil
}

func (s *Service) queueFailure(policy Policy, campaignID string, err error) (Result, error) {
	if policy.Queue != nil && policy.Queue.OnError == "open" && s.allowFailOpen && dependencyFailure(err) {
		observability.Request("fail_open")
		if s.logger != nil {
			s.logger.Warn("admission failed open", "policy", policy.ID, "error", logging.Redact(err.Error()))
		}
		return Result{Status: 200, Body: joinBody{Decision: "fail_open", PolicyID: policy.ID, CampaignID: campaignID}}, nil
	}
	switch {
	case errors.Is(err, queue.ErrFull):
		observability.Request("rejected")
		return Result{}, codedError{status: 503, code: "queue_full", msg: "queue is full"}
	case errors.Is(err, queue.ErrExpired):
		return Result{}, codedError{status: 503, code: "expired", msg: "queue is expired"}
	case errors.Is(err, queue.ErrClosed):
		return Result{}, codedError{status: 503, code: "closed", msg: "queue is not admitting"}
	case errors.Is(err, queue.ErrInvalid):
		return Result{}, invalid("session_id is invalid")
	case errors.Is(err, queue.ErrConflict):
		return Result{}, fmt.Errorf("%w: queue discipline is immutable", ErrConflict)
	case errors.Is(err, queue.ErrNotFound):
		return Result{}, ErrNotFound
	case errors.Is(err, admission.ErrReplayed):
		observability.Validation("replayed")
		observability.Request("rejected")
		return Result{}, codedError{status: 403, code: "replayed", msg: "admission token was already used"}
	case errors.Is(err, admission.ErrToken):
		return Result{}, badToken
	default:
		return Result{}, err
	}
}

var badToken = codedError{status: 400, code: "invalid_token", msg: "admission token is invalid"}

func dependencyFailure(err error) bool {
	return err != nil &&
		!errors.Is(err, queue.ErrFull) &&
		!errors.Is(err, queue.ErrInvalid) &&
		!errors.Is(err, queue.ErrConflict) &&
		!errors.Is(err, queue.ErrNotFound) &&
		!errors.Is(err, queue.ErrExpired) &&
		!errors.Is(err, queue.ErrClosed) &&
		!errors.Is(err, queue.ErrInactive) &&
		!errors.Is(err, queue.ErrExhausted) &&
		!errors.Is(err, admission.ErrReplayed) &&
		!errors.Is(err, admission.ErrToken)
}

func sessionBody(policyID, campaignID string, sess queue.Session) joinBody {
	body := joinBody{
		PolicyID:      policyID,
		CampaignID:    campaignID,
		SessionID:     sess.ID,
		State:         string(sess.State),
		Position:      sess.Position,
		WaitingAhead:  sess.WaitingAhead,
		EstimateKnown: sess.EstimateKnown,
		QueueWaiting:  sess.QueueWaiting,
		QueueAdmitted: sess.QueueAdmitted,
	}
	if sess.EstimateKnown {
		body.EstimatedWait = sess.EstimatedWait.Milliseconds()
	}
	return body
}

// QueueStatus reports one session. The session id is a bearer for that queue.
func (s *Service) QueueStatus(ctx context.Context, p Principal, policyID, sessionID string) (Result, error) {
	policy, err := s.ownedQueue(ctx, p.OrgID, policyID)
	if err != nil {
		return Result{}, err
	}
	qctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	sess, err := s.engine.Status(qctx, policy.ID, sessionID)
	if err != nil {
		return s.queueFailure(policy, "", err)
	}
	body := sessionBody(policy.ID, "", sess)
	body.Decision = string(sess.State)
	return Result{Status: 200, Body: body}, nil
}

// Leave removes a waiting or admitted session.
func (s *Service) Leave(ctx context.Context, p Principal, body []byte) (Result, error) {
	var in struct {
		PolicyID  string `json:"policy_id"`
		SessionID string `json:"session_id"`
	}
	if err := decodeJSON(body, &in); err != nil {
		return Result{}, err
	}
	policy, err := s.ownedQueue(ctx, p.OrgID, in.PolicyID)
	if err != nil {
		return Result{}, err
	}
	qctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	sess, err := s.engine.Leave(qctx, policy.ID, in.SessionID)
	if err != nil {
		return s.queueFailure(policy, "", err)
	}
	bodyOut := sessionBody(policy.ID, "", sess)
	bodyOut.Decision = string(sess.State)
	return Result{Status: 200, Body: bodyOut}, nil
}

// Validate checks a token and, for a single-use policy, consumes it.
func (s *Service) Validate(ctx context.Context, p Principal, body []byte, consume bool) (Result, error) {
	var in struct {
		Token string `json:"token"`
	}
	if err := decodeJSON(body, &in); err != nil {
		return Result{}, err
	}
	if in.Token == "" {
		return Result{}, badToken
	}
	claims, err := s.keys.Verify(in.Token, time.Now())
	if err != nil {
		observability.Validation("invalid")
		return Result{}, badToken
	}
	policy, err := s.ownedQueue(ctx, p.OrgID, claims.Queue)
	if err != nil {
		if errors.Is(err, ErrNotFound) || errors.Is(err, ErrInvalid) {
			observability.Validation("invalid")
			return Result{}, badToken
		}
		return Result{}, err
	}
	qctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	sess, err := s.engine.Status(qctx, policy.ID, claims.Session)
	if err != nil {
		return s.queueFailure(policy, claims.Campaign, err)
	}
	if sess.State != queue.StateAdmitted {
		observability.Validation("revoked")
		return Result{Status: 200, Body: joinBody{Decision: "revoked", PolicyID: policy.ID, SessionID: claims.Session, State: string(sess.State)}}, nil
	}
	if consume && policy.Queue != nil && policy.Queue.Replay == "single_use" {
		ttl := time.Until(time.Unix(claims.Expires, 0))
		if err := admission.UseOnce(qctx, s.redis, claims.ID, ttl); err != nil {
			return s.queueFailure(policy, claims.Campaign, err)
		}
	}
	bodyOut := sessionBody(policy.ID, claims.Campaign, sess)
	observability.Validation("valid")
	bodyOut.Decision = "admitted"
	return Result{Status: 200, Body: bodyOut}, nil
}

// Activity sums the Redis counts for policies targeted by a campaign.
// Session ids are not returned.
func (s *Service) Activity(ctx context.Context, p Principal, campaignID string) (Result, error) {
	if err := requireUUID(campaignID); err != nil {
		return Result{}, err
	}
	if err := ownCampaign(ctx, s.pool, p.OrgID, campaignID); err != nil {
		return Result{}, missing(err)
	}
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT policy_id FROM campaign_policies WHERE campaign_id = $1
	`, campaignID)
	if err != nil {
		return Result{}, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return Result{}, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return Result{}, err
	}
	qctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	waiting, admitted := 0, 0
	for _, id := range ids {
		sess, err := s.engine.Status(qctx, id, "0000000000000000")
		if errors.Is(err, queue.ErrNotFound) || errors.Is(err, queue.ErrInvalid) {
			continue
		}
		if err != nil {
			return Result{}, err
		}
		waiting += sess.QueueWaiting
		admitted += sess.QueueAdmitted
	}
	return Result{Status: 200, Body: map[string]int{"waiting": waiting, "admitted": admitted, "policies": len(ids)}}, nil
}

// ListQueues reports live waiting and admitted counts for the organization's queue policies.
// Session ids are not included. A policy with no Redis queue yet is configured false.
func (s *Service) ListQueues(ctx context.Context, p Principal) (Result, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, name FROM policies
		WHERE organization_id = $1 AND action = 'queue'
		ORDER BY name
		LIMIT 100
	`, p.OrgID)
	if err != nil {
		return Result{}, err
	}
	defer rows.Close()
	type row struct{ id, name string }
	var policies []row
	for rows.Next() {
		var item row
		if err := rows.Scan(&item.id, &item.name); err != nil {
			return Result{}, err
		}
		policies = append(policies, item)
	}
	if err := rows.Err(); err != nil {
		return Result{}, err
	}
	qctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out := make([]map[string]any, 0, len(policies))
	for _, item := range policies {
		view := map[string]any{"policy_id": item.id, "name": item.name, "waiting": 0, "admitted": 0, "configured": false}
		sess, err := s.engine.Status(qctx, item.id, "0000000000000000")
		if errors.Is(err, queue.ErrNotFound) || errors.Is(err, queue.ErrInvalid) {
			out = append(out, view)
			continue
		}
		if err != nil {
			return Result{}, err
		}
		view["waiting"] = sess.QueueWaiting
		view["admitted"] = sess.QueueAdmitted
		view["configured"] = true
		out = append(out, view)
	}
	return Result{Status: 200, Body: map[string]any{"data": out}}, nil
}

func (s *Service) ownedQueue(ctx context.Context, org, id string) (Policy, error) {
	if err := requireUUID(id); err != nil {
		return Policy{}, err
	}
	item, err := scanPolicy(s.pool.QueryRow(ctx, `SELECT `+policySelect+` FROM policies WHERE id = $1 AND organization_id = $2`, id, org))
	if err != nil {
		return Policy{}, missing(err)
	}
	if item.Action != "queue" || item.Queue == nil {
		return Policy{}, invalid("policy is not a queue")
	}
	return item, nil
}

func (s *Service) resolve(ctx context.Context, org, host, path, method string, now time.Time) (Policy, string, string, string, error) {
	var domainID, defaultID string
	var enabled bool
	var policyPtr *string
	err := s.pool.QueryRow(ctx, `
		SELECT id, default_policy_id, enabled FROM domains
		WHERE host = $1 AND organization_id = $2
	`, host, org).Scan(&domainID, &policyPtr, &enabled)
	if err != nil {
		return Policy{}, "", "", "", missing(err)
	}
	if !enabled {
		return Policy{}, "", "", "", ErrNotFound
	}
	if policyPtr != nil {
		defaultID = *policyPtr
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, path, match_kind, methods, policy_id, stream, position, created_at, updated_at
		FROM routes WHERE domain_id = $1
	`, domainID)
	if err != nil {
		return Policy{}, "", "", "", err
	}
	defer rows.Close()
	var routes []Route
	for rows.Next() {
		route, err := scanRoute(rows)
		if err != nil {
			return Policy{}, "", "", "", err
		}
		routes = append(routes, route)
	}
	if err := rows.Err(); err != nil {
		return Policy{}, "", "", "", err
	}
	brows, err := s.pool.Query(ctx, `
		SELECT c.id, c.status, c.starts_at, c.ends_at, cp.policy_id, cp.route_id
		FROM campaign_policies cp
		JOIN campaigns c ON c.id = cp.campaign_id
		WHERE cp.domain_id = $1 AND c.organization_id = $2
	`, domainID, org)
	if err != nil {
		return Policy{}, "", "", "", err
	}
	defer brows.Close()
	var bindings []binding
	ids := map[string]bool{}
	if defaultID != "" {
		ids[defaultID] = true
	}
	for _, route := range routes {
		ids[route.PolicyID] = true
	}
	for brows.Next() {
		var item binding
		var start, end *time.Time
		var route *string
		if err := brows.Scan(&item.CampaignID, &item.Status, &start, &end, &item.PolicyID, &route); err != nil {
			return Policy{}, "", "", "", err
		}
		if start != nil {
			item.Starts = *start
		}
		if end != nil {
			item.Ends = *end
		}
		if route != nil {
			item.RouteID = *route
		}
		ids[item.PolicyID] = true
		bindings = append(bindings, item)
	}
	if err := brows.Err(); err != nil {
		return Policy{}, "", "", "", err
	}
	policies := map[string]Policy{}
	for id := range ids {
		item, err := scanPolicy(s.pool.QueryRow(ctx, `SELECT `+policySelect+` FROM policies WHERE id = $1 AND organization_id = $2`, id, org))
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return Policy{}, "", "", "", err
		}
		policies[item.ID] = item
	}
	policy, campaignID, match, pattern, ok := choose(routes, policies, defaultID, bindings, path, method, now)
	if !ok {
		return Policy{}, "", "", "", rejected
	}
	return policy, campaignID, match, pattern, nil
}
