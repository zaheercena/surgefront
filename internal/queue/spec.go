package queue

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"regexp"
	"time"
)

const (
	minSessionTTL   = time.Second
	maxSessionTTL   = 24 * time.Hour
	maxQueueTTL     = 30 * 24 * time.Hour
	maxAdmissionGap = 24 * time.Hour
	maxQueueSize    = 1_000_000
	maxAdmitBatch   = 1000
)

// Discipline selects how waiting sessions are ordered.
type Discipline string

const (
	// FIFO admits the oldest waiting session first.
	FIFO Discipline = "fifo"
	// Priority admits a higher priority first and keeps FIFO order inside one priority.
	Priority Discipline = "priority"
)

// State is the lifecycle of one session.
type State string

const (
	StateWaiting  State = "waiting"
	StateAdmitted State = "admitted"
	StateExpired  State = "expired"
	StateLeft     State = "left"
	StateAbsent   State = "absent"
)

var (
	// ErrNotFound means the queue or session does not exist.
	ErrNotFound = errors.New("queue not found")
	// ErrFull means a new session would exceed the waiting capacity.
	ErrFull = errors.New("queue is full")
	// ErrExpired means the queue deadline has passed.
	ErrExpired = errors.New("queue is expired")
	// ErrClosed means the queue is not accepting new sessions or admissions.
	ErrClosed = errors.New("queue is not admitting")
	// ErrConflict means a configure call tried to change an immutable field.
	ErrConflict = errors.New("queue discipline is immutable")
	// ErrInactive means the session id can no longer join.
	ErrInactive = errors.New("session is no longer active")
	// ErrInvalid means the caller passed a value the engine rejects.
	ErrInvalid = errors.New("invalid queue request")
	// ErrExhausted means the queue has used its sequence space.
	ErrExhausted = errors.New("queue sequence space is exhausted")
)

var (
	queueIDPattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
	sessionIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{16,64}$`)
)

// Spec is the configuration shared by every instance that uses a queue.
// Discipline and MaxPriority are fixed after the first successful Configure.
// A later Configure updates the other fields. A positive QueueTTL moves the
// deadline to the time of that call plus QueueTTL. Zero clears the deadline.
type Spec struct {
	ID              string
	Discipline      Discipline
	Capacity        int
	AdmissionCount  int
	AdmissionWindow time.Duration
	MaxAdmitted     int
	SessionTTL      time.Duration
	AdmissionTTL    time.Duration
	QueueTTL        time.Duration
	MaxPriority     int
	Enabled         bool
}

// Validate checks the bounds the engine will store.
func (s Spec) Validate() error {
	var errs []error
	if !queueIDPattern.MatchString(s.ID) {
		errs = append(errs, errors.New("queue id must be 1-64 characters and start with a letter or digit"))
	}
	switch s.Discipline {
	case FIFO:
		if s.MaxPriority != 0 {
			errs = append(errs, errors.New("fifo queues must set max priority to 0"))
		}
	case Priority:
		if s.MaxPriority < 1 || s.MaxPriority > 10_000 {
			errs = append(errs, errors.New("priority queues must set max priority between 1 and 10000"))
		}
	default:
		errs = append(errs, errors.New("discipline must be fifo or priority"))
	}
	if s.Capacity < 1 || s.Capacity > maxQueueSize {
		errs = append(errs, fmt.Errorf("capacity must be between 1 and %d", maxQueueSize))
	}
	if s.AdmissionCount < 1 || s.AdmissionCount > maxQueueSize {
		errs = append(errs, fmt.Errorf("admission count must be between 1 and %d", maxQueueSize))
	}
	if s.AdmissionWindow < time.Millisecond || s.AdmissionWindow > maxAdmissionGap {
		errs = append(errs, errors.New("admission window must be between 1ms and 24h"))
	}
	if s.MaxAdmitted < 1 || s.MaxAdmitted > maxQueueSize {
		errs = append(errs, fmt.Errorf("max admitted must be between 1 and %d", maxQueueSize))
	}
	if s.SessionTTL < minSessionTTL || s.SessionTTL > maxSessionTTL {
		errs = append(errs, errors.New("session ttl must be between 1s and 24h"))
	}
	if s.AdmissionTTL < minSessionTTL || s.AdmissionTTL > maxSessionTTL {
		errs = append(errs, errors.New("admission ttl must be between 1s and 24h"))
	}
	if s.QueueTTL < 0 || (s.QueueTTL > 0 && s.QueueTTL < time.Second) || s.QueueTTL > maxQueueTTL {
		errs = append(errs, errors.New("queue ttl must be 0 or between 1s and 720h"))
	}
	return errors.Join(errs...)
}

// Session is one visitor's place in a queue.
//
// Position is 1-based while the session is waiting and 0 otherwise.
// EstimatedWait is position divided by the configured admission rate, which
// treats that rate as the bottleneck. EstimateKnown is false when the session
// is not waiting or the rate cannot be expressed.
type Session struct {
	ID            string
	QueueID       string
	State         State
	Priority      int
	Position      int
	WaitingAhead  int
	EstimatedWait time.Duration
	EstimateKnown bool
	EnqueuedAt    time.Time
	AdmittedAt    time.Time
	ExpiresAt     time.Time
	QueueWaiting  int
	QueueAdmitted int
}

// AdmitResult is one atomic admission call.
// Admitted is empty when the rate, the concurrency cap, or the waiting room
// has nothing to grant. That condition is not an error.
type AdmitResult struct {
	Admitted []Session
	Waiting  int
	Active   int
}

// CleanupResult reports one sweep of a queue.
type CleanupResult struct {
	ExpiredWaiting  int
	ExpiredAdmitted int
	Waiting         int
	Admitted        int
}

// NewSessionID returns a random 128-bit session id.
// Callers that retry Join must reuse the same id. The id is the capability
// used for status, heartbeat, and leave.
func NewSessionID() (string, error) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("session id: %w", err)
	}
	return hex.EncodeToString(buf[:]), nil
}

// EstimateWait returns how long a 1-based position is expected to wait.
// The result is position * window / count. It is false when the inputs cannot
// produce a duration.
func EstimateWait(position, count int, window time.Duration) (time.Duration, bool) {
	if position <= 0 || count <= 0 || window <= 0 {
		return 0, false
	}
	if time.Duration(position) > time.Duration(math.MaxInt64)/window {
		return 0, false
	}
	return window * time.Duration(position) / time.Duration(count), true
}

func validateSessionID(id string) error {
	if !sessionIDPattern.MatchString(id) {
		return errors.New("session id must be 16-64 characters from letters, digits, underscore, or hyphen")
	}
	return nil
}

func enabledBit(v bool) string {
	if v {
		return "1"
	}
	return "0"
}
