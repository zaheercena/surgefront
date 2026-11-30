// Package retry runs an operation with bounded exponential backoff and jitter.
package retry

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"time"

	"github.com/zaheercena/surgefront/internal/logging"
)

// Options controls how many times an operation is attempted.
type Options struct {
	Attempts int
	Initial  time.Duration
	Max      time.Duration
}

type permanentError struct {
	err error
}

func (e *permanentError) Error() string { return e.err.Error() }

func (e *permanentError) Unwrap() error { return e.err }

// Permanent marks err as a configuration or validation failure that must not be retried.
func Permanent(err error) error {
	if err == nil {
		return nil
	}
	return &permanentError{err: err}
}

func isPermanent(err error) bool {
	var target *permanentError
	return errors.As(err, &target)
}

// Do calls fn until it succeeds, a permanent error is returned, the context ends,
// or the attempt budget is spent. Backoff is full jitter between zero and the current delay.
func Do(ctx context.Context, logger *slog.Logger, name string, opt Options, fn func(context.Context) error) error {
	if opt.Attempts < 1 {
		return fmt.Errorf("%s: attempts must be positive", name)
	}
	if opt.Initial <= 0 {
		return fmt.Errorf("%s: initial backoff must be positive", name)
	}
	if opt.Max < opt.Initial {
		opt.Max = opt.Initial
	}

	delay := opt.Initial
	var last error
	for attempt := 1; attempt <= opt.Attempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		err := fn(ctx)
		if err == nil {
			return nil
		}
		last = err
		if isPermanent(err) || ctx.Err() != nil || attempt == opt.Attempts {
			break
		}
		if logger != nil {
			logger.WarnContext(ctx, "operation failed",
				"operation", name,
				"attempt", attempt,
				"attempts", opt.Attempts,
				"error", logging.Redact(err.Error()),
			)
		}
		if err := sleep(ctx, jitter(delay)); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if delay > opt.Max/2 {
			delay = opt.Max
		} else {
			delay *= 2
		}
	}
	if ctx.Err() != nil {
		return fmt.Errorf("%s: %w", name, ctx.Err())
	}
	return fmt.Errorf("%s: %w", name, last)
}

func jitter(delay time.Duration) time.Duration {
	if delay <= 0 {
		return 0
	}
	return time.Duration(rand.Int64N(int64(delay) + 1))
}

func sleep(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
