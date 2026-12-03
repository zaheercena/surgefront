// Package app composes the SurgeFront process.
package app

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"sync/atomic"

	goredis "github.com/redis/go-redis/v9"

	"github.com/zaheercena/surgefront/internal/admission"
	"github.com/zaheercena/surgefront/internal/api"
	"github.com/zaheercena/surgefront/internal/buildinfo"
	"github.com/zaheercena/surgefront/internal/config"
	"github.com/zaheercena/surgefront/internal/control"
	"github.com/zaheercena/surgefront/internal/health"
	"github.com/zaheercena/surgefront/internal/logging"
	"github.com/zaheercena/surgefront/internal/middleware"
	"github.com/zaheercena/surgefront/internal/migrate"
	"github.com/zaheercena/surgefront/internal/observability"
	proxypkg "github.com/zaheercena/surgefront/internal/proxy"
	"github.com/zaheercena/surgefront/internal/queue"
	"github.com/zaheercena/surgefront/internal/server"
	"github.com/zaheercena/surgefront/internal/storage/postgres"
	redisdb "github.com/zaheercena/surgefront/internal/storage/redis"
	"github.com/zaheercena/surgefront/migrations"
)

// App is one SurgeFront process.
type App struct {
	cfg    config.Config
	logger *slog.Logger
	bound  atomic.Value
}

// New returns an application. A nil logger writes JSON to stderr.
func New(cfg config.Config, logger *slog.Logger) *App {
	if logger == nil {
		logger = logging.New(nil, cfg.Log.Level, cfg.Log.Format)
	}
	return &App{cfg: cfg, logger: logger}
}

// Migrate applies embedded SQL migrations and closes the database session.
func (a *App) Migrate(ctx context.Context) error {
	a.logPosture()
	conn, err := postgres.Connect(ctx, a.logger, a.cfg.Database, a.cfg.Startup)
	if err != nil {
		return err
	}
	defer conn.Close(context.Background())
	if err := migrate.Apply(ctx, a.logger, conn, migrations.FS); err != nil {
		return err
	}
	return nil
}

// Serve connects dependencies and listens until ctx is canceled.
// Liveness stays available when a dependency later fails. Readiness does not.
// The process does not listen until both connections succeed.
func (a *App) Serve(ctx context.Context) error {
	a.logPosture()
	if err := observability.Configure(a.cfg.MetricsToken, a.cfg.OTLPEndpoint); err != nil {
		return err
	}
	pool, err := postgres.OpenPool(ctx, a.logger, a.cfg.Database, a.cfg.Startup)
	if err != nil {
		return err
	}
	defer pool.Close()

	rdb, err := redisdb.Connect(ctx, a.logger, a.cfg.Redis, a.cfg.Startup)
	if err != nil {
		return err
	}
	defer func() { _ = rdb.Close() }()

	cleanCtx, cleanCancel := context.WithCancel(ctx)
	cleanDone := make(chan struct{})
	var gate *proxypkg.Proxy
	go func() {
		defer close(cleanDone)
		queue.New(rdb).RunCleaner(cleanCtx, a.logger, a.cfg.QueueCleanupInterval)
	}()
	defer func() {
		cleanCancel()
		<-cleanDone
		if gate != nil {
			<-gate.Done()
		}
	}()

	cleanup := a.cfg.QueueCleanupInterval.String()
	if a.cfg.QueueCleanupInterval == 0 {
		cleanup = "disabled"
	}
	a.logger.Info("dependencies connected",
		"database", config.RedactURL(a.cfg.Database.URL),
		"redis", config.RedactURL(a.cfg.Redis.URL),
		"queue_cleanup", cleanup,
	)

	keys, err := admission.ParseKeys(a.cfg.TokenKeys)
	if err != nil {
		return err
	}
	var proxyHandler http.Handler
	if a.cfg.ProxyConfig != "" {
		gate, err = a.startProxy(cleanCtx, rdb, keys)
		if err != nil {
			return err
		}
		proxyHandler = gate
	}
	apiHandler := api.NewServer(a.logger, buildinfo.Version, a.cfg.ReadinessTimeout, []health.Checker{
		health.CheckFunc{Label: "postgres", Fn: pool.Ping},
		health.CheckFunc{Label: "redis", Fn: func(ctx context.Context) error {
			return rdb.Ping(ctx).Err()
		}},
	}, control.New(control.Options{
		Pool:          pool,
		Redis:         rdb,
		Keys:          keys,
		AllowFailOpen: a.cfg.AllowFailOpen,
		Logger:        a.logger,
	}))
	if gate != nil {
		api.EnableAdmission(apiHandler, a.cfg.AdmissionToken, gate)
	}
	var dashboard http.Handler
	if a.cfg.Dashboard != "" {
		dashboard, err = api.NewDashboard(a.cfg.Dashboard)
		if err != nil {
			return fmt.Errorf("dashboard: %w", err)
		}
		a.logger.Info("dashboard enabled", "dir", a.cfg.Dashboard)
	}
	handler := api.Dispatch(apiHandler, proxyHandler, dashboard)
	httpServer := &http.Server{
		Handler:           middleware.Wrap(a.logger, handler),
		ReadHeaderTimeout: a.cfg.HTTP.ReadHeaderTimeout,
		ReadTimeout:       a.cfg.HTTP.ReadTimeout,
		WriteTimeout:      a.cfg.HTTP.WriteTimeout,
		IdleTimeout:       a.cfg.HTTP.IdleTimeout,
		ErrorLog:          slog.NewLogLogger(a.logger.Handler(), slog.LevelError),
		MaxHeaderBytes:    64 << 10,
	}
	if proxyHandler != nil {
		// Header timeout still applies. Body and stream deadlines are set per request.
		httpServer.ReadTimeout = 0
		httpServer.WriteTimeout = 0
	}
	ln, err := net.Listen("tcp", a.cfg.HTTP.Addr)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	addr := ln.Addr().String()
	a.bound.Store(addr)
	a.logger.Info("http server listening", "addr", addr)
	return server.Run(ctx, a.logger, httpServer, ln, a.cfg.HTTP.ShutdownTimeout)
}

func (a *App) startProxy(ctx context.Context, rdb *goredis.Client, keys admission.Keys) (*proxypkg.Proxy, error) {
	raw, err := os.ReadFile(a.cfg.ProxyConfig)
	if err != nil {
		return nil, fmt.Errorf("proxy config: %w", err)
	}
	cfg, err := proxypkg.Parse(raw, a.cfg.Env, a.cfg.AllowFailOpen)
	if err != nil {
		return nil, err
	}
	gate, err := proxypkg.New(cfg, queue.New(rdb), rdb, keys, a.logger, a.cfg.Env, nil)
	if err != nil {
		return nil, err
	}
	primeCtx, primeCancel := context.WithTimeout(ctx, cfg.DialTimeout+cfg.ResponseHeaderTimeout)
	gate.Prime(primeCtx)
	primeCancel()
	go gate.Run(ctx)
	a.logger.Info("proxy configured", "domains", len(cfg.Domains), "upstreams", len(cfg.Upstreams))
	if cfg.AllowLoopback {
		a.logger.Warn("loopback upstreams are allowed")
	}
	return gate, nil
}

func (a *App) logPosture() {
	a.logger.Info("starting",
		"version", buildinfo.Version,
		"commit", buildinfo.Commit,
		"env", string(a.cfg.Env),
	)
	if a.cfg.Env != config.EnvProduction {
		a.logger.Warn("development mode allows insecure datastore transport")
		return
	}
	if a.cfg.Database.AllowInsecure {
		a.logger.Warn("insecure database connections are allowed")
	}
	if a.cfg.Redis.AllowInsecure {
		a.logger.Warn("insecure redis connections are allowed")
	}
	if a.cfg.MetricsToken == "" {
		a.logger.Warn("metrics endpoint has no bearer token")
	}
}

// CreateOrganization inserts a tenant. Run migrate before calling it.
func (a *App) CreateOrganization(ctx context.Context, name, slug string) (string, error) {
	pool, err := postgres.OpenPool(ctx, a.logger, a.cfg.Database, a.cfg.Startup)
	if err != nil {
		return "", err
	}
	defer pool.Close()
	return control.CreateOrganization(ctx, pool, name, slug)
}

// IssueAPIKey creates an API key and returns the secret once.
func (a *App) IssueAPIKey(ctx context.Context, orgSlug, name string, scopes []string) (control.APIKey, error) {
	pool, err := postgres.OpenPool(ctx, a.logger, a.cfg.Database, a.cfg.Startup)
	if err != nil {
		return control.APIKey{}, err
	}
	defer pool.Close()
	return control.IssueAPIKey(ctx, pool, orgSlug, name, scopes)
}

// boundAddr is set after the listener is bound. Tests in this package read it.
func (a *App) boundAddr() string {
	v, _ := a.bound.Load().(string)
	return v
}
