// Package control is the PostgreSQL control plane and the admission API.
//
// API keys authenticate every request except health, readiness, and the OpenAPI
// document. A key belongs to one organization. Scopes are the permissions.
// control:write implies control:read. keys:manage implies control:read.
// Membership roles are not consulted; user sessions are not issued here.
//
// The YAML proxy does not read these rows. HTTP enforcement stays on the proxy
// file. This package enforces the stored policies for the admission API.
package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	goredis "github.com/redis/go-redis/v9"

	"github.com/zaheercena/surgefront/internal/admission"
	"github.com/zaheercena/surgefront/internal/queue"
)

const (
	// ScopeRead lists and reads control-plane records.
	ScopeRead = "control:read"
	// ScopeWrite creates and edits control-plane records.
	ScopeWrite = "control:write"
	// ScopeAdmit calls the queue and admission endpoints.
	ScopeAdmit = "admission"
	// ScopeKeys creates and revokes API keys.
	ScopeKeys = "keys:manage"
)

const (
	defaultRateLimit  = 100
	defaultRateWindow = 10 * time.Second
	pageDefault       = 50
	pageMax           = 100
)

var (
	// ErrUnauthorized means the bearer token is missing or rejected.
	ErrUnauthorized = errors.New("unauthorized")
	// ErrForbidden means the key does not have the required scope.
	ErrForbidden = errors.New("forbidden")
	// ErrNotFound means the record is not in the caller's organization.
	ErrNotFound = errors.New("not found")
	// ErrConflict means a unique field or an immutable field collided.
	ErrConflict = errors.New("conflict")
	// ErrInvalid means the request body or query is rejected.
	ErrInvalid = errors.New("invalid")
	// ErrReferenced means another record still points at this one.
	ErrReferenced = errors.New("referenced")
	// ErrRateLimited means the key exceeded its request window.
	ErrRateLimited = errors.New("rate limited")
	// ErrIdempotency means the key was reused with a different body.
	ErrIdempotency = errors.New("idempotency conflict")
)

var idemKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{8,128}$`)

// FieldError is a client-safe validation message.
type FieldError struct {
	Msg string
}

func (e FieldError) Error() string { return e.Msg }

func (e FieldError) Unwrap() error { return ErrInvalid }

func (e codedError) Error() string { return e.msg }

// StatusCode is the HTTP status for a coded error.
func (e codedError) StatusCode() int { return e.status }

// ErrorCode is the public error code.
func (e codedError) ErrorCode() string { return e.code }

func invalid(msg string) error { return FieldError{Msg: msg} }

// codedError is an HTTP failure with a stable public code.
type codedError struct {
	status int
	code   string
	msg    string
}

// RateError is returned when a key exceeds its window.
type RateError struct {
	RetryAfter int
}

func (e RateError) Error() string { return "rate limited" }

func (e RateError) Unwrap() error { return ErrRateLimited }

// Principal is the organization and scopes of an authenticated key.
type Principal struct {
	KeyID  string
	OrgID  string
	Scopes map[string]bool
}

// Allows reports whether the key may perform scope.
func (p Principal) Allows(scope string) bool {
	if p.Scopes[scope] {
		return true
	}
	if scope == ScopeRead && (p.Scopes[ScopeWrite] || p.Scopes[ScopeKeys]) {
		return true
	}
	return false
}

// Options configures the control plane.
type Options struct {
	Pool          *pgxpool.Pool
	Redis         *goredis.Client
	Keys          admission.Keys
	AllowFailOpen bool
	RateLimit     int
	RateWindow    time.Duration
	Logger        *slog.Logger
}

// Service serves control-plane and admission operations.
type Service struct {
	pool          *pgxpool.Pool
	redis         *goredis.Client
	engine        *queue.Engine
	keys          admission.Keys
	allowFailOpen bool
	rateLimit     int
	rateWindow    time.Duration
	logger        *slog.Logger
}

// New returns a service. Pool and Redis must be non-nil.
func New(opts Options) *Service {
	limit := opts.RateLimit
	if limit <= 0 {
		limit = defaultRateLimit
	}
	window := opts.RateWindow
	if window <= 0 {
		window = defaultRateWindow
	}
	return &Service{
		pool:          opts.Pool,
		redis:         opts.Redis,
		engine:        queue.New(opts.Redis),
		keys:          opts.Keys,
		allowFailOpen: opts.AllowFailOpen,
		rateLimit:     limit,
		rateWindow:    window,
		logger:        opts.Logger,
	}
}

// Result is an HTTP payload. Raw is set when a stored idempotent response is replayed.
type Result struct {
	Status int
	Body   any
	Raw    json.RawMessage
}

func (s *Service) once(ctx context.Context, org, idem, hash string, write func(pgx.Tx) (int, any, error)) (Result, error) {
	if idem == "" {
		var status int
		var payload any
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			var err error
			status, payload, err = write(tx)
			return err
		})
		if err != nil {
			return Result{}, mapWrite(err)
		}
		return Result{Status: status, Body: payload}, nil
	}
	if !idemKeyPattern.MatchString(idem) {
		return Result{}, invalid("idempotency key must be 8-128 letters, digits, underscores, or hyphens")
	}
	var result Result
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM idempotency_keys WHERE organization_id = $1 AND created_at < clock_timestamp() - interval '24 hours'`, org); err != nil {
			return err
		}
		var inserted int
		err := tx.QueryRow(ctx, `
			INSERT INTO idempotency_keys (organization_id, idempotency_key, request_hash, status_code, response)
			VALUES ($1, $2, $3, 0, 'null'::jsonb)
			ON CONFLICT DO NOTHING
			RETURNING 1
		`, org, idem, hash).Scan(&inserted)
		if errors.Is(err, pgx.ErrNoRows) {
			var storedHash string
			var status int
			var raw []byte
			if err := tx.QueryRow(ctx, `
				SELECT request_hash, status_code, response
				FROM idempotency_keys
				WHERE organization_id = $1 AND idempotency_key = $2
			`, org, idem).Scan(&storedHash, &status, &raw); err != nil {
				return err
			}
			if storedHash != hash {
				return fmt.Errorf("%w: idempotency key was used with a different request", ErrIdempotency)
			}
			if status == 0 {
				return fmt.Errorf("%w: idempotency key is already in progress", ErrConflict)
			}
			result = Result{Status: status, Raw: raw}
			return nil
		}
		if err != nil {
			return err
		}
		status, payload, err := write(tx)
		if err != nil {
			return err
		}
		body, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE idempotency_keys SET status_code = $3, response = $4
			WHERE organization_id = $1 AND idempotency_key = $2
		`, org, idem, status, body); err != nil {
			return err
		}
		result = Result{Status: status, Body: payload}
		return nil
	})
	if err != nil {
		return Result{}, mapWrite(err)
	}
	return result, nil
}

func writeAudit(ctx context.Context, tx pgx.Tx, org, actor, action, kind, id string) error {
	var actorID, resource any
	if actor != "" {
		actorID = actor
	}
	if id != "" {
		resource = id
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO audit_logs (organization_id, actor_key_id, action, resource_type, resource_id)
		VALUES ($1, $2, $3, $4, $5)
	`, org, actorID, action, kind, resource)
	return err
}

func mapWrite(err error) error {
	if err == nil {
		return nil
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return err
	}
	switch pgErr.Code {
	case "23505":
		return fmt.Errorf("%w: %s", ErrConflict, uniqueMessage(pgErr.ConstraintName))
	case "23503":
		return fmt.Errorf("%w: resource is still referenced", ErrReferenced)
	case "23514":
		return invalid("value is outside the allowed range")
	default:
		return err
	}
}

func uniqueMessage(constraint string) string {
	switch constraint {
	case "domains_host_unique":
		return "host is already registered"
	case "routes_identity_unique":
		return "route already exists"
	case "api_keys_prefix_unique":
		return "key prefix collision; retry"
	case "organizations_slug_unique":
		return "slug is already in use"
	case "campaign_policies_route_unique", "campaign_policies_domain_unique":
		return "target already exists"
	case "memberships_organization_user_unique":
		return "member already exists"
	default:
		return "name is already in use"
	}
}

func missing(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}
