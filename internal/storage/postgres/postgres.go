// Package postgres opens PostgreSQL connections for SurgeFront.
package postgres

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/zaheercena/surgefront/internal/config"
	"github.com/zaheercena/surgefront/internal/retry"
)

// Connect opens one session, retrying transient dial failures.
// Migrations use one session because advisory locks are session scoped.
func Connect(ctx context.Context, logger *slog.Logger, db config.Database, startup config.Startup) (*pgx.Conn, error) {
	var conn *pgx.Conn
	err := retry.Do(ctx, logger, "postgres", retryOptions(startup), func(ctx context.Context) error {
		if conn != nil {
			_ = conn.Close(ctx)
			conn = nil
		}
		c, err := dial(ctx, db)
		if err != nil {
			return err
		}
		conn = c
		return nil
	})
	if err != nil {
		return nil, err
	}
	return conn, nil
}

// OpenPool opens a connection pool and confirms it with Ping.
func OpenPool(ctx context.Context, logger *slog.Logger, db config.Database, startup config.Startup) (*pgxpool.Pool, error) {
	var pool *pgxpool.Pool
	err := retry.Do(ctx, logger, "postgres", retryOptions(startup), func(ctx context.Context) error {
		if pool != nil {
			pool.Close()
			pool = nil
		}
		p, err := newPool(ctx, db)
		if err != nil {
			return err
		}
		pingCtx, cancel := context.WithTimeout(ctx, db.ConnectTimeout)
		defer cancel()
		if err := p.Ping(pingCtx); err != nil {
			p.Close()
			return fmt.Errorf("ping: %w", err)
		}
		pool = p
		return nil
	})
	if err != nil {
		return nil, err
	}
	return pool, nil
}

func dial(ctx context.Context, db config.Database) (*pgx.Conn, error) {
	cfg, err := pgx.ParseConfig(db.URL)
	if err != nil {
		return nil, retry.Permanent(fmt.Errorf("parse database url: %w", err))
	}
	cfg.ConnectTimeout = db.ConnectTimeout
	if cfg.RuntimeParams == nil {
		cfg.RuntimeParams = map[string]string{}
	}
	cfg.RuntimeParams["application_name"] = "surgefront-migrate"
	dialCtx, cancel := context.WithTimeout(ctx, db.ConnectTimeout)
	defer cancel()
	conn, err := pgx.ConnectConfig(dialCtx, cfg)
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	return conn, nil
}

func newPool(ctx context.Context, db config.Database) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(db.URL)
	if err != nil {
		return nil, retry.Permanent(fmt.Errorf("parse database url: %w", err))
	}
	cfg.MaxConns = db.MaxConns
	cfg.MinConns = db.MinConns
	cfg.MaxConnLifetime = db.MaxConnLifetime
	cfg.MaxConnLifetimeJitter = db.MaxConnLifetime / 10
	cfg.MaxConnIdleTime = db.MaxConnIdleTime
	cfg.HealthCheckPeriod = 30 * time.Second
	cfg.ConnConfig.ConnectTimeout = db.ConnectTimeout
	if cfg.ConnConfig.RuntimeParams == nil {
		cfg.ConnConfig.RuntimeParams = map[string]string{}
	}
	cfg.ConnConfig.RuntimeParams["application_name"] = "surgefront"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, retry.Permanent(fmt.Errorf("create pool: %w", err))
	}
	return pool, nil
}

func retryOptions(startup config.Startup) retry.Options {
	return retry.Options{
		Attempts: startup.Attempts,
		Initial:  startup.InitialBackoff,
		Max:      startup.MaxBackoff,
	}
}
