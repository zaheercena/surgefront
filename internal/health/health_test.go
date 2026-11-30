package health_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/zaheercena/surgefront/internal/health"
)

func TestRunPreservesOrderAndFailure(t *testing.T) {
	report := health.Run(context.Background(), []health.Checker{
		health.CheckFunc{Label: "postgres", Fn: func(context.Context) error {
			time.Sleep(20 * time.Millisecond)
			return nil
		}},
		health.CheckFunc{Label: "redis", Fn: func(context.Context) error {
			return errors.New("closed")
		}},
	})
	if report.Ready {
		t.Fatal("expected not ready")
	}
	if len(report.Checks) != 2 || report.Checks[0].Name != "postgres" || !report.Checks[0].OK {
		t.Fatalf("checks = %#v", report.Checks)
	}
	if report.Checks[1].Name != "redis" || report.Checks[1].OK || report.Checks[1].Err == nil {
		t.Fatalf("redis check = %#v", report.Checks[1])
	}
}

func TestRunEmptyIsNotReady(t *testing.T) {
	report := health.Run(context.Background(), nil)
	if report.Ready {
		t.Fatal("empty checks must not be ready")
	}
}

func TestRunRecoversFromPanic(t *testing.T) {
	report := health.Run(context.Background(), []health.Checker{
		health.CheckFunc{Label: "postgres", Fn: func(context.Context) error {
			panic("boom")
		}},
	})
	if report.Ready || report.Checks[0].OK || report.Checks[0].Err == nil {
		t.Fatalf("report = %#v", report)
	}
}

func TestRunHonorsDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	report := health.Run(ctx, []health.Checker{
		health.CheckFunc{Label: "postgres", Fn: func(ctx context.Context) error {
			<-ctx.Done()
			return ctx.Err()
		}},
	})
	if report.Ready || report.Checks[0].OK {
		t.Fatal("deadline must fail the check")
	}
}

func TestNilChecker(t *testing.T) {
	report := health.Run(context.Background(), []health.Checker{nil})
	if report.Ready || report.Checks[0].Name != "unknown" {
		t.Fatalf("report = %#v", report)
	}
}
