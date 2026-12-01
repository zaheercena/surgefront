// Package queue is the distributed waiting-room engine.
//
// Redis is the only source of truth. Every admission, join, and expiry change
// runs as one Lua script, so two SurgeFront processes sharing a Redis primary
// cannot grant the same session or pass the admission cap. There is no
// in-memory fallback. A Redis error fails the operation.
//
// Ordering is strict for clients of that primary: FIFO pops the oldest
// sequence, and priority pops the highest priority and then the oldest
// sequence. A replica that is behind, or a Redis failover that loses the
// latest write, can drop or reorder the tail. Redis Cluster is not a target
// of this phase. Keys for one queue share a hash tag so they can move to a
// single slot later.
//
// Clocks come from Redis TIME. Session ids are bearer capabilities. Signed
// admission tokens are not issued here.
package queue

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"github.com/zaheercena/surgefront/internal/observability"
)

// Engine stores queue state in Redis.
type Engine struct {
	rdb *goredis.Client
}

// New uses client for every queue operation. client must be non-nil.
// The process Redis client is safe to share. Command retries stay disabled
// on that client; a lost reply is retried by the caller with the same session id.
func New(client *goredis.Client) *Engine {
	if client == nil {
		panic("queue: nil redis client")
	}
	return &Engine{rdb: client}
}

// Configure creates a queue or updates its mutable fields.
func (e *Engine) Configure(ctx context.Context, spec Spec) error {
	if err := spec.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	row, err := e.run(ctx, "configure", configureScript, redisKeys(spec.ID),
		string(spec.Discipline),
		spec.Capacity,
		spec.AdmissionCount,
		spec.AdmissionWindow.Milliseconds(),
		spec.MaxAdmitted,
		spec.SessionTTL.Milliseconds(),
		spec.AdmissionTTL.Milliseconds(),
		spec.QueueTTL.Milliseconds(),
		spec.MaxPriority,
		enabledBit(spec.Enabled),
	)
	if err != nil {
		return fmt.Errorf("queue configure: %w", err)
	}
	if err := mapCode(field(row, 0)); err != nil {
		return err
	}
	return nil
}

// Join adds a session or returns the session that already uses this id.
// An existing waiting session keeps its place and its priority. Its waiting
// deadline is refreshed. An existing admission is returned unchanged.
// A left or expired id returns ErrInactive and does not create a new session.
func (e *Engine) Join(ctx context.Context, queueID, sessionID string, priority int) (Session, error) {
	if err := e.ids(queueID, sessionID); err != nil {
		return Session{}, err
	}
	row, err := e.run(ctx, "join", joinScript, redisKeys(queueID), sessionID, priority)
	return e.finishSession(ctx, "queue join", queueID, sessionID, row, err)
}

// Leave removes a waiting or admitted session. A second call is a no-op.
// An unknown session returns an absent session and a nil error.
func (e *Engine) Leave(ctx context.Context, queueID, sessionID string) (Session, error) {
	if err := e.ids(queueID, sessionID); err != nil {
		return Session{}, err
	}
	row, err := e.run(ctx, "leave", leaveScript, redisKeys(queueID), sessionID)
	return e.finishSession(ctx, "queue leave", queueID, sessionID, row, err)
}

// Touch extends a waiting session. An admission is returned without a new deadline.
func (e *Engine) Touch(ctx context.Context, queueID, sessionID string) (Session, error) {
	if err := e.ids(queueID, sessionID); err != nil {
		return Session{}, err
	}
	row, err := e.run(ctx, "touch", touchScript, redisKeys(queueID), sessionID)
	return e.finishSession(ctx, "queue touch", queueID, sessionID, row, err)
}

// Status reports a session and prunes expired records it has to inspect.
// An unknown session in a known queue has state absent and a nil error.
func (e *Engine) Status(ctx context.Context, queueID, sessionID string) (Session, error) {
	if err := e.ids(queueID, sessionID); err != nil {
		return Session{}, err
	}
	row, err := e.run(ctx, "status", statusScript, redisKeys(queueID), sessionID)
	return e.finishSession(ctx, "queue status", queueID, sessionID, row, err)
}

// Admit grants up to limit waiting sessions in one atomic script.
// The grant count is limited by the token bucket, the number of free
// admission slots, and the number of waiting sessions.
func (e *Engine) Admit(ctx context.Context, queueID string, limit int) (AdmitResult, error) {
	if !queueIDPattern.MatchString(queueID) {
		return AdmitResult{}, fmt.Errorf("%w: queue id", ErrInvalid)
	}
	if limit < 1 || limit > maxAdmitBatch {
		return AdmitResult{}, fmt.Errorf("%w: admit limit must be between 1 and %d", ErrInvalid, maxAdmitBatch)
	}
	row, err := e.run(ctx, "admit", admitScript, redisKeys(queueID), limit)
	if err != nil {
		return AdmitResult{}, fmt.Errorf("queue admit: %w", err)
	}
	code := field(row, 0)
	if code == "expired" {
		if err := e.drainExpired(ctx, queueID); err != nil {
			return AdmitResult{}, fmt.Errorf("queue admit: %w", err)
		}
		return AdmitResult{}, ErrExpired
	}
	if err := mapCode(code); err != nil {
		return AdmitResult{}, err
	}
	n := atoi(field(row, 1))
	if n < 0 || len(row) < 2+n*5+4 {
		return AdmitResult{}, errors.New("queue admit: short reply")
	}
	result := AdmitResult{Admitted: make([]Session, 0, n)}
	for i := 0; i < n; i++ {
		base := 2 + i*5
		result.Admitted = append(result.Admitted, Session{
			ID:         field(row, base),
			QueueID:    queueID,
			State:      StateAdmitted,
			Priority:   atoi(field(row, base+1)),
			EnqueuedAt: unixMilli(atoi64(field(row, base+2))),
			AdmittedAt: unixMilli(atoi64(field(row, base+3))),
			ExpiresAt:  unixMilli(atoi64(field(row, base+4))),
		})
	}
	tail := 2 + n*5
	result.Waiting = atoi(field(row, tail))
	result.Active = atoi(field(row, tail+1))
	for i := range result.Admitted {
		result.Admitted[i].QueueWaiting = result.Waiting
		result.Admitted[i].QueueAdmitted = result.Active
		wait := result.Admitted[i].AdmittedAt.Sub(result.Admitted[i].EnqueuedAt).Seconds()
		if !result.Admitted[i].EnqueuedAt.IsZero() && !result.Admitted[i].AdmittedAt.IsZero() && wait >= 0 {
			observability.Wait(wait)
		}
	}
	observability.Queue(queueID, result.Waiting, result.Active)
	return result, nil
}

// Cleanup removes expired waiting sessions, expired admissions, and session
// records whose grace period has ended. It repeats until the batch is done.
func (e *Engine) Cleanup(ctx context.Context, queueID string) (CleanupResult, error) {
	if !queueIDPattern.MatchString(queueID) {
		return CleanupResult{}, fmt.Errorf("%w: queue id", ErrInvalid)
	}
	var total CleanupResult
	rounds := maxQueueSize/200 + 2
	for i := 0; i < rounds; i++ {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		row, err := e.run(ctx, "cleanup", cleanupScript, redisKeys(queueID))
		if err != nil {
			return total, fmt.Errorf("queue cleanup: %w", err)
		}
		if field(row, 0) == "missing" {
			if i == 0 {
				return CleanupResult{}, ErrNotFound
			}
			return total, nil
		}
		if err := mapCode(field(row, 0)); err != nil {
			return total, err
		}
		total.ExpiredWaiting += atoi(field(row, 1))
		total.ExpiredAdmitted += atoi(field(row, 2))
		total.Waiting = atoi(field(row, 3))
		total.Admitted = atoi(field(row, 4))
		if field(row, 5) != "1" {
			return total, nil
		}
	}
	return total, errors.New("queue cleanup did not finish")
}

// Delete removes the queue and every session immediately.
func (e *Engine) Delete(ctx context.Context, queueID string) error {
	if !queueIDPattern.MatchString(queueID) {
		return fmt.Errorf("%w: queue id", ErrInvalid)
	}
	row, err := e.run(ctx, "delete", deleteScript, redisKeys(queueID))
	if err != nil {
		return fmt.Errorf("queue delete: %w", err)
	}
	if err := mapCode(field(row, 0)); err != nil {
		return err
	}
	return nil
}

func (e *Engine) ids(queueID, sessionID string) error {
	if !queueIDPattern.MatchString(queueID) {
		return fmt.Errorf("%w: queue id", ErrInvalid)
	}
	if err := validateSessionID(sessionID); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return nil
}

func (e *Engine) finishSession(ctx context.Context, op, queueID, sessionID string, row []string, err error) (Session, error) {
	if err != nil {
		return Session{}, fmt.Errorf("%s: %w", op, err)
	}
	code := field(row, 0)
	if code == "expired" {
		if err := e.drainExpired(ctx, queueID); err != nil {
			return Session{}, fmt.Errorf("%s: %w", op, err)
		}
		return Session{}, ErrExpired
	}
	sess, _ := parseSession(queueID, sessionID, row)
	if code == "inactive" {
		observability.Queue(queueID, sess.QueueWaiting, sess.QueueAdmitted)
		return sess, ErrInactive
	}
	if err := mapCode(code); err != nil {
		return Session{}, err
	}
	observability.Queue(queueID, sess.QueueWaiting, sess.QueueAdmitted)
	return sess, nil
}

func (e *Engine) drainExpired(ctx context.Context, queueID string) error {
	_, err := e.Cleanup(ctx, queueID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

func (e *Engine) run(ctx context.Context, op string, script *goredis.Script, keys []string, args ...any) ([]string, error) {
	start := time.Now()
	value, err := script.Run(ctx, e.rdb, keys, args...).Result()
	observability.Redis(op, err, time.Since(start).Seconds())
	if err != nil {
		return nil, err
	}
	return asStrings(value)
}

func redisKeys(queueID string) []string {
	prefix := "sf:q:{" + queueID + "}:"
	return []string{
		prefix + "meta",
		prefix + "seq",
		prefix + "waiting",
		prefix + "waiting_exp",
		prefix + "admitted",
		prefix + "bucket",
		prefix + "sessions",
		prefix + "done",
	}
}

func parseSession(queueID, sessionID string, row []string) (Session, string) {
	code := field(row, 0)
	window := time.Duration(atoi64(field(row, 11))) * time.Millisecond
	sess := Session{
		ID:            sessionID,
		QueueID:       queueID,
		State:         State(field(row, 1)),
		Priority:      atoi(field(row, 2)),
		Position:      atoi(field(row, 3)),
		WaitingAhead:  atoi(field(row, 4)),
		EnqueuedAt:    unixMilli(atoi64(field(row, 5))),
		AdmittedAt:    unixMilli(atoi64(field(row, 6))),
		ExpiresAt:     unixMilli(atoi64(field(row, 7))),
		QueueWaiting:  atoi(field(row, 8)),
		QueueAdmitted: atoi(field(row, 9)),
	}
	if sess.State == "" {
		sess.State = StateAbsent
	}
	if sess.State == StateWaiting {
		if wait, ok := EstimateWait(sess.Position, atoi(field(row, 10)), window); ok {
			sess.EstimatedWait = wait
			sess.EstimateKnown = true
		}
	}
	return sess, code
}

func mapCode(code string) error {
	switch code {
	case "ok":
		return nil
	case "missing":
		return ErrNotFound
	case "full":
		return ErrFull
	case "expired":
		return ErrExpired
	case "closed":
		return ErrClosed
	case "conflict":
		return ErrConflict
	case "inactive":
		return ErrInactive
	case "absent":
		return ErrNotFound
	case "bad_priority":
		return fmt.Errorf("%w: priority is outside the queue range", ErrInvalid)
	case "bad_session":
		return fmt.Errorf("%w: session", ErrInvalid)
	case "exhausted":
		return ErrExhausted
	default:
		return fmt.Errorf("queue: unexpected result %q", code)
	}
}

func asStrings(value any) ([]string, error) {
	items, ok := value.([]any)
	if !ok {
		return nil, fmt.Errorf("queue: unexpected reply %T", value)
	}
	out := make([]string, len(items))
	for i, item := range items {
		switch typed := item.(type) {
		case string:
			out[i] = typed
		case int64:
			out[i] = strconv.FormatInt(typed, 10)
		default:
			return nil, fmt.Errorf("queue: unexpected reply element %T", item)
		}
	}
	return out, nil
}

func field(row []string, index int) string {
	if index < 0 || index >= len(row) {
		return ""
	}
	return row[index]
}

func atoi(value string) int {
	n, err := strconv.Atoi(value)
	if err != nil {
		return 0
	}
	return n
}

func atoi64(value string) int64 {
	n, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0
	}
	return n
}

func unixMilli(ms int64) time.Time {
	if ms <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms).UTC()
}

var (
	configureScript = goredis.NewScript(configureScriptSource)
	joinScript      = goredis.NewScript(joinScriptSource)
	leaveScript     = goredis.NewScript(leaveScriptSource)
	touchScript     = goredis.NewScript(touchScriptSource)
	statusScript    = goredis.NewScript(statusScriptSource)
	admitScript     = goredis.NewScript(admitScriptSource)
	cleanupScript   = goredis.NewScript(cleanupScriptSource)
	deleteScript    = goredis.NewScript(deleteScriptSource)
)
