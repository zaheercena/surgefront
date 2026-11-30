// Package redis opens Redis clients for SurgeFront.
//
// Command retries inside the client are disabled. Startup retries live in
// the caller, and later phases must choose retries explicitly for idempotent work.
package redis

import (
	"context"
	"fmt"
	"log/slog"

	goredis "github.com/redis/go-redis/v9"

	"github.com/zaheercena/surgefront/internal/config"
	"github.com/zaheercena/surgefront/internal/retry"
)

// Open parses a client. It does not dial.
func Open(db config.Redis) (*goredis.Client, error) {
	opt, err := goredis.ParseURL(db.URL)
	if err != nil {
		return nil, fmt.Errorf("parse redis url: %w", err)
	}
	opt.DialTimeout = db.DialTimeout
	opt.ReadTimeout = db.ReadTimeout
	opt.WriteTimeout = db.WriteTimeout
	opt.PoolSize = db.PoolSize
	opt.MinIdleConns = 0
	opt.ClientName = "surgefront"
	// Negative MaxRetries disables client retries. Zero would restore the default of 3.
	opt.MaxRetries = -1
	opt.ContextTimeoutEnabled = true
	return goredis.NewClient(opt), nil
}

// Connect opens a client and confirms it with Ping, retrying transient failures.
func Connect(ctx context.Context, logger *slog.Logger, db config.Redis, startup config.Startup) (*goredis.Client, error) {
	var client *goredis.Client
	err := retry.Do(ctx, logger, "redis", retry.Options{
		Attempts: startup.Attempts,
		Initial:  startup.InitialBackoff,
		Max:      startup.MaxBackoff,
	}, func(ctx context.Context) error {
		if client != nil {
			_ = client.Close()
			client = nil
		}
		c, err := Open(db)
		if err != nil {
			return retry.Permanent(err)
		}
		pingCtx, cancel := context.WithTimeout(ctx, db.DialTimeout)
		defer cancel()
		if err := c.Ping(pingCtx).Err(); err != nil {
			_ = c.Close()
			return fmt.Errorf("ping: %w", err)
		}
		client = c
		return nil
	})
	if err != nil {
		return nil, err
	}
	return client, nil
}
