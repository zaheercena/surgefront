package proxy

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	goredis "github.com/redis/go-redis/v9"
)

// ErrUnknownQueue means the name is not a queue policy in the proxy file.
var ErrUnknownQueue = errors.New("queue not found")

func admissionKey(name string) string {
	return "sf:max_admitted:" + name
}

func storedAdmissionLimit(ctx context.Context, rdb *goredis.Client, name string) (int, bool, error) {
	raw, err := rdb.Get(ctx, admissionKey(name)).Result()
	if errors.Is(err, goredis.Nil) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("admission limit: %w", err)
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 0, false, nil
	}
	return n, true, nil
}

// AdmissionLimit returns the current cap for a queue policy.
func (p *Proxy) AdmissionLimit(name string) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	policy, err := p.queuePolicy(name)
	if err != nil {
		return 0, err
	}
	return policy.Queue.MaxAdmitted, nil
}

// SetAdmissionLimit changes how many visitors may hold an admission.
// The new cap is stored in Redis and applied on the next admission decision.
// People who already hold an admission keep it until it expires.
func (p *Proxy) SetAdmissionLimit(ctx context.Context, name string, max int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	policy, err := p.queuePolicy(name)
	if err != nil {
		return err
	}
	spec := policy.Queue
	spec.MaxAdmitted = max
	if err := p.engine.Configure(ctx, spec); err != nil {
		return err
	}
	if err := p.redis.Set(ctx, admissionKey(name), strconv.Itoa(max), 0).Err(); err != nil {
		return fmt.Errorf("admission limit: %w", err)
	}
	policy.Queue.MaxAdmitted = max
	return nil
}

func (p *Proxy) queuePolicy(name string) (*Policy, error) {
	policy := p.cfg.Policies[name]
	if policy == nil || policy.Action != actionQueue {
		return nil, ErrUnknownQueue
	}
	return policy, nil
}
