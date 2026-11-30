package retry_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/zaheercena/surgefront/internal/retry"
)

func TestDoSucceedsAfterTransientFailures(t *testing.T) {
	var calls int
	err := retry.Do(context.Background(), nil, "redis", retry.Options{
		Attempts: 4,
		Initial:  time.Millisecond,
		Max:      2 * time.Millisecond,
	}, func(context.Context) error {
		calls++
		if calls < 3 {
			return errors.New("temporary")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if calls != 3 {
		t.Fatalf("calls = %d", calls)
	}
}

func TestDoStopsOnPermanentError(t *testing.T) {
	var calls int
	err := retry.Do(context.Background(), nil, "postgres", retry.Options{
		Attempts: 5,
		Initial:  time.Millisecond,
		Max:      time.Millisecond,
	}, func(context.Context) error {
		calls++
		return retry.Permanent(errors.New("bad url"))
	})
	if err == nil || calls != 1 {
		t.Fatalf("err = %v, calls = %d", err, calls)
	}
}

func TestDoStopsWhenContextIsCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := retry.Do(ctx, nil, "postgres", retry.Options{
		Attempts: 5,
		Initial:  time.Millisecond,
		Max:      time.Millisecond,
	}, func(context.Context) error {
		return errors.New("down")
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}

func TestDoExhaustsAttempts(t *testing.T) {
	var calls int
	err := retry.Do(context.Background(), nil, "redis", retry.Options{
		Attempts: 2,
		Initial:  time.Millisecond,
		Max:      time.Millisecond,
	}, func(context.Context) error {
		calls++
		return errors.New("down")
	})
	if err == nil || calls != 2 {
		t.Fatalf("err = %v, calls = %d", err, calls)
	}
}
