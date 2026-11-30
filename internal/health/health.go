// Package health checks whether the process can serve traffic.
package health

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

// Checker probes one dependency.
type Checker interface {
	Name() string
	Check(context.Context) error
}

// CheckFunc is a Checker backed by a function.
type CheckFunc struct {
	Label string
	Fn    func(context.Context) error
}

// Name returns the check name.
func (c CheckFunc) Name() string { return c.Label }

// Check runs the function.
func (c CheckFunc) Check(ctx context.Context) error {
	if c.Fn == nil {
		return errors.New("nil check")
	}
	return c.Fn(ctx)
}

// Check is the outcome of one dependency probe.
type Check struct {
	Name string
	OK   bool
	Err  error
}

// Report is the combined readiness result.
// An empty checker list is not ready, so a miswired process fails closed.
type Report struct {
	Ready  bool
	Checks []Check
}

// Run probes every checker in parallel and preserves the input order.
// A panicking checker is reported as failed.
func Run(ctx context.Context, checkers []Checker) Report {
	if len(checkers) == 0 {
		return Report{Ready: false}
	}
	results := make([]Check, len(checkers))
	var wg sync.WaitGroup
	for i, checker := range checkers {
		wg.Add(1)
		go func(i int, checker Checker) {
			defer wg.Done()
			results[i] = runOne(ctx, checker)
		}(i, checker)
	}
	wg.Wait()
	ready := true
	for _, result := range results {
		if !result.OK {
			ready = false
			break
		}
	}
	return Report{Ready: ready, Checks: results}
}

func runOne(ctx context.Context, checker Checker) (result Check) {
	if checker == nil {
		return Check{Name: "unknown", Err: errors.New("nil checker")}
	}
	result.Name = checker.Name()
	defer func() {
		if recovered := recover(); recovered != nil {
			result.OK = false
			result.Err = fmt.Errorf("panic: %v", recovered)
		}
	}()
	err := checker.Check(ctx)
	result.OK = err == nil
	result.Err = err
	return result
}
