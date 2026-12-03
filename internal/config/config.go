// Package config loads and validates SurgeFront process configuration.
//
// Configuration comes from environment variables prefixed with SURGEFRONT_.
// The default environment is production. Production refuses plaintext
// database and Redis connections, and it refuses well-known development passwords.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Env is the deployment mode that selects safety checks.
type Env string

const (
	EnvProduction  Env = "production"
	EnvDevelopment Env = "development"
)

// Needs selects which dependencies a command requires.
type Needs struct {
	Database bool
	Redis    bool
}

// Lookup reads one environment variable. os.LookupEnv satisfies it.
type Lookup func(key string) (string, bool)

// Config is the validated process configuration.
type Config struct {
	Env                  Env
	HTTP                 HTTP
	Database             Database
	Redis                Redis
	Log                  Log
	Startup              Startup
	ReadinessTimeout     time.Duration
	QueueCleanupInterval time.Duration
	ProxyConfig          string
	TokenKeys            string
	AllowFailOpen        bool
	Dashboard            string
	MetricsToken         string
	AdmissionToken       string
	OTLPEndpoint         string
}

// HTTP is the public server configuration.
type HTTP struct {
	Addr              string
	ShutdownTimeout   time.Duration
	ReadHeaderTimeout time.Duration
	ReadTimeout       time.Duration
	WriteTimeout      time.Duration
	IdleTimeout       time.Duration
}

// Database is the PostgreSQL connection configuration.
type Database struct {
	URL             string
	MaxConns        int32
	MinConns        int32
	ConnectTimeout  time.Duration
	MaxConnLifetime time.Duration
	MaxConnIdleTime time.Duration
	AllowInsecure   bool
}

// Redis is the Redis connection configuration.
type Redis struct {
	URL           string
	DialTimeout   time.Duration
	ReadTimeout   time.Duration
	WriteTimeout  time.Duration
	PoolSize      int
	AllowInsecure bool
}

// Log selects the slog handler.
type Log struct {
	Level  slog.Level
	Format string
}

// Startup controls connection attempts during process start.
type Startup struct {
	Attempts       int
	InitialBackoff time.Duration
	MaxBackoff     time.Duration
}

// Load reads configuration and checks syntactic constraints.
// Dependency URLs may be empty; call Validate before starting a command that needs them.
func Load(lookup Lookup) (Config, error) {
	if lookup == nil {
		lookup = func(string) (string, bool) { return "", false }
	}
	l := loader{lookup: lookup}
	var errs []error

	cfg := Config{
		Env: EnvProduction,
		HTTP: HTTP{
			Addr:              ":8080",
			ShutdownTimeout:   15 * time.Second,
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       30 * time.Second,
			WriteTimeout:      30 * time.Second,
			IdleTimeout:       60 * time.Second,
		},
		Database: Database{
			MaxConns:        10,
			MinConns:        0,
			ConnectTimeout:  5 * time.Second,
			MaxConnLifetime: 30 * time.Minute,
			MaxConnIdleTime: 5 * time.Minute,
		},
		Redis: Redis{
			DialTimeout:  5 * time.Second,
			ReadTimeout:  3 * time.Second,
			WriteTimeout: 3 * time.Second,
			PoolSize:     20,
		},
		Log: Log{Level: slog.LevelInfo, Format: "json"},
		Startup: Startup{
			Attempts:       10,
			InitialBackoff: 200 * time.Millisecond,
			MaxBackoff:     5 * time.Second,
		},
		ReadinessTimeout:     2 * time.Second,
		QueueCleanupInterval: 30 * time.Second,
	}

	if v, ok, err := l.optional("SURGEFRONT_ENV"); err != nil {
		errs = append(errs, err)
	} else if ok {
		switch strings.ToLower(v) {
		case string(EnvProduction):
			cfg.Env = EnvProduction
		case string(EnvDevelopment):
			cfg.Env = EnvDevelopment
		default:
			errs = append(errs, errors.New("SURGEFRONT_ENV must be development or production"))
		}
	}

	if v, ok, err := l.optional("SURGEFRONT_HTTP_ADDR"); err != nil {
		errs = append(errs, err)
	} else if ok {
		cfg.HTTP.Addr = v
	}
	if err := validateAddr(cfg.HTTP.Addr); err != nil {
		errs = append(errs, err)
	}

	cfg.HTTP.ShutdownTimeout = l.duration("SURGEFRONT_SHUTDOWN_TIMEOUT", cfg.HTTP.ShutdownTimeout, 2*time.Minute, &errs)
	cfg.HTTP.ReadHeaderTimeout = l.duration("SURGEFRONT_READ_HEADER_TIMEOUT", cfg.HTTP.ReadHeaderTimeout, time.Minute, &errs)
	cfg.HTTP.ReadTimeout = l.duration("SURGEFRONT_READ_TIMEOUT", cfg.HTTP.ReadTimeout, 5*time.Minute, &errs)
	cfg.HTTP.WriteTimeout = l.duration("SURGEFRONT_WRITE_TIMEOUT", cfg.HTTP.WriteTimeout, 5*time.Minute, &errs)
	cfg.HTTP.IdleTimeout = l.duration("SURGEFRONT_IDLE_TIMEOUT", cfg.HTTP.IdleTimeout, 10*time.Minute, &errs)
	if cfg.HTTP.ReadTimeout < cfg.HTTP.ReadHeaderTimeout {
		errs = append(errs, errors.New("SURGEFRONT_READ_TIMEOUT must be greater than or equal to SURGEFRONT_READ_HEADER_TIMEOUT"))
	}

	if v, ok, err := l.optional("SURGEFRONT_DATABASE_URL"); err != nil {
		errs = append(errs, err)
	} else if ok {
		cfg.Database.URL = v
	}
	maxConns := l.integer("SURGEFRONT_DATABASE_MAX_CONNS", int(cfg.Database.MaxConns), 1, 1000, &errs)
	minConns := l.integer("SURGEFRONT_DATABASE_MIN_CONNS", int(cfg.Database.MinConns), 0, 1000, &errs)
	if minConns > maxConns {
		errs = append(errs, errors.New("SURGEFRONT_DATABASE_MIN_CONNS must not exceed SURGEFRONT_DATABASE_MAX_CONNS"))
	}
	cfg.Database.MaxConns = int32(maxConns)
	cfg.Database.MinConns = int32(minConns)
	cfg.Database.ConnectTimeout = l.duration("SURGEFRONT_DATABASE_CONNECT_TIMEOUT", cfg.Database.ConnectTimeout, time.Minute, &errs)
	cfg.Database.MaxConnLifetime = l.duration("SURGEFRONT_DATABASE_MAX_CONN_LIFETIME", cfg.Database.MaxConnLifetime, 24*time.Hour, &errs)
	cfg.Database.MaxConnIdleTime = l.duration("SURGEFRONT_DATABASE_MAX_CONN_IDLE_TIME", cfg.Database.MaxConnIdleTime, time.Hour, &errs)
	cfg.Database.AllowInsecure = l.bool("SURGEFRONT_INSECURE_DATABASE", false, &errs)

	if v, ok, err := l.optional("SURGEFRONT_REDIS_URL"); err != nil {
		errs = append(errs, err)
	} else if ok {
		cfg.Redis.URL = v
	}
	cfg.Redis.DialTimeout = l.duration("SURGEFRONT_REDIS_DIAL_TIMEOUT", cfg.Redis.DialTimeout, time.Minute, &errs)
	cfg.Redis.ReadTimeout = l.duration("SURGEFRONT_REDIS_READ_TIMEOUT", cfg.Redis.ReadTimeout, time.Minute, &errs)
	cfg.Redis.WriteTimeout = l.duration("SURGEFRONT_REDIS_WRITE_TIMEOUT", cfg.Redis.WriteTimeout, time.Minute, &errs)
	cfg.Redis.PoolSize = l.integer("SURGEFRONT_REDIS_POOL_SIZE", cfg.Redis.PoolSize, 1, 1000, &errs)
	cfg.Redis.AllowInsecure = l.bool("SURGEFRONT_INSECURE_REDIS", false, &errs)

	if v, ok, err := l.optional("SURGEFRONT_LOG_LEVEL"); err != nil {
		errs = append(errs, err)
	} else if ok {
		switch strings.ToLower(v) {
		case "debug":
			cfg.Log.Level = slog.LevelDebug
		case "info":
			cfg.Log.Level = slog.LevelInfo
		case "warn", "warning":
			cfg.Log.Level = slog.LevelWarn
		case "error":
			cfg.Log.Level = slog.LevelError
		default:
			errs = append(errs, errors.New("SURGEFRONT_LOG_LEVEL must be debug, info, warn, or error"))
		}
	}
	if v, ok, err := l.optional("SURGEFRONT_LOG_FORMAT"); err != nil {
		errs = append(errs, err)
	} else if ok {
		switch strings.ToLower(v) {
		case "json", "text":
			cfg.Log.Format = strings.ToLower(v)
		default:
			errs = append(errs, errors.New("SURGEFRONT_LOG_FORMAT must be json or text"))
		}
	}

	cfg.Startup.Attempts = l.integer("SURGEFRONT_STARTUP_ATTEMPTS", cfg.Startup.Attempts, 1, 100, &errs)
	cfg.Startup.InitialBackoff = l.duration("SURGEFRONT_STARTUP_BACKOFF", cfg.Startup.InitialBackoff, 30*time.Second, &errs)
	cfg.Startup.MaxBackoff = l.duration("SURGEFRONT_STARTUP_BACKOFF_MAX", cfg.Startup.MaxBackoff, time.Minute, &errs)
	if cfg.Startup.MaxBackoff < cfg.Startup.InitialBackoff {
		errs = append(errs, errors.New("SURGEFRONT_STARTUP_BACKOFF_MAX must be greater than or equal to SURGEFRONT_STARTUP_BACKOFF"))
	}
	cfg.ReadinessTimeout = l.duration("SURGEFRONT_READINESS_TIMEOUT", cfg.ReadinessTimeout, 30*time.Second, &errs)
	cfg.QueueCleanupInterval = l.cleanupInterval(cfg.QueueCleanupInterval, &errs)
	if v, ok, err := l.optional("SURGEFRONT_PROXY_CONFIG"); err != nil {
		errs = append(errs, err)
	} else if ok {
		cfg.ProxyConfig = v
	}
	if v, ok, err := l.optional("SURGEFRONT_TOKEN_KEYS"); err != nil {
		errs = append(errs, err)
	} else if ok {
		cfg.TokenKeys = v
	}
	cfg.AllowFailOpen = l.bool("SURGEFRONT_ALLOW_FAIL_OPEN", false, &errs)
	if v, ok, err := l.optional("SURGEFRONT_DASHBOARD"); err != nil {
		errs = append(errs, err)
	} else if ok {
		cfg.Dashboard = v
	}
	if v, ok, err := l.optional("SURGEFRONT_METRICS_TOKEN"); err != nil {
		errs = append(errs, err)
	} else if ok {
		if len(v) < 16 || len(v) > 200 || strings.ContainsAny(v, " \t\r\n") {
			errs = append(errs, errors.New("SURGEFRONT_METRICS_TOKEN must be 16-200 characters without spaces"))
		}
		cfg.MetricsToken = v
	}
	if v, ok, err := l.optional("SURGEFRONT_ADMISSION_TOKEN"); err != nil {
		errs = append(errs, err)
	} else if ok {
		if len(v) < 16 || len(v) > 200 || strings.ContainsAny(v, " \t\r\n") {
			errs = append(errs, errors.New("SURGEFRONT_ADMISSION_TOKEN must be 16-200 characters without spaces"))
		}
		cfg.AdmissionToken = v
	}
	if v, ok, err := l.optional("SURGEFRONT_OTLP_ENDPOINT"); err != nil {
		errs = append(errs, err)
	} else if ok {
		parsed, err := url.Parse(v)
		if err != nil || parsed.Host == "" || parsed.User != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.RawQuery != "" || parsed.Fragment != "" {
			errs = append(errs, errors.New("SURGEFRONT_OTLP_ENDPOINT must be an http or https origin without userinfo, query, or fragment"))
		}
		cfg.OTLPEndpoint = strings.TrimRight(v, "/")
	}

	if err := errors.Join(errs...); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// Validate checks the dependencies required by a command.
// A URL that is present is checked even when that dependency is not required.
func (c Config) Validate(needs Needs) error {
	var errs []error
	if needs.Database || c.Database.URL != "" {
		if c.Database.URL == "" {
			errs = append(errs, errors.New("SURGEFRONT_DATABASE_URL is required"))
		} else if err := validateDatabaseURL(c.Database.URL, c.Env, c.Database.AllowInsecure); err != nil {
			errs = append(errs, err)
		}
	}
	if needs.Redis || c.Redis.URL != "" {
		if c.Redis.URL == "" {
			errs = append(errs, errors.New("SURGEFRONT_REDIS_URL is required"))
		} else if err := validateRedisURL(c.Redis.URL, c.Env, c.Redis.AllowInsecure); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// MapLookup adapts a map to Lookup. It is intended for tests.
func MapLookup(values map[string]string) Lookup {
	return func(key string) (string, bool) {
		v, ok := values[key]
		return v, ok
	}
}

// RedactURL returns a copy of raw with any userinfo removed.
// Unparseable values become the literal "redacted" so secrets are not echoed back.
func RedactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "redacted"
	}
	if u.User != nil {
		u.User = url.User("redacted")
	}
	return u.String()
}

type loader struct {
	lookup Lookup
}

func (l loader) optional(key string) (string, bool, error) {
	v, ok := l.lookup(key)
	if !ok {
		return "", false, nil
	}
	v = strings.TrimSpace(v)
	if v == "" {
		return "", true, fmt.Errorf("%s is empty", key)
	}
	return v, true, nil
}

func (l loader) duration(key string, fallback, max time.Duration, errs *[]error) time.Duration {
	v, ok, err := l.optional(key)
	if err != nil {
		*errs = append(*errs, err)
		return fallback
	}
	if !ok {
		return fallback
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		*errs = append(*errs, fmt.Errorf("%s: %w", key, err))
		return fallback
	}
	if d <= 0 {
		*errs = append(*errs, fmt.Errorf("%s must be positive", key))
		return fallback
	}
	if d > max {
		*errs = append(*errs, fmt.Errorf("%s must be at most %s", key, max))
		return fallback
	}
	return d
}

func (l loader) cleanupInterval(fallback time.Duration, errs *[]error) time.Duration {
	const key = "SURGEFRONT_QUEUE_CLEANUP_INTERVAL"
	v, ok, err := l.optional(key)
	if err != nil {
		*errs = append(*errs, err)
		return fallback
	}
	if !ok {
		return fallback
	}
	if v == "0" {
		return 0
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		*errs = append(*errs, fmt.Errorf("%s: %w", key, err))
		return fallback
	}
	if d < time.Second || d > 10*time.Minute {
		*errs = append(*errs, errors.New("SURGEFRONT_QUEUE_CLEANUP_INTERVAL must be 0 or between 1s and 10m"))
		return fallback
	}
	return d
}

func (l loader) integer(key string, fallback, min, max int, errs *[]error) int {
	v, ok, err := l.optional(key)
	if err != nil {
		*errs = append(*errs, err)
		return fallback
	}
	if !ok {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		*errs = append(*errs, fmt.Errorf("%s: %w", key, err))
		return fallback
	}
	if n < min || n > max {
		*errs = append(*errs, fmt.Errorf("%s must be between %d and %d", key, min, max))
		return fallback
	}
	return n
}

func (l loader) bool(key string, fallback bool, errs *[]error) bool {
	v, ok, err := l.optional(key)
	if err != nil {
		*errs = append(*errs, err)
		return fallback
	}
	if !ok {
		return fallback
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		*errs = append(*errs, fmt.Errorf("%s: %w", key, err))
		return fallback
	}
	return b
}

func validateAddr(addr string) error {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("SURGEFRONT_HTTP_ADDR: %w", err)
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 0 || n > 65535 {
		return errors.New("SURGEFRONT_HTTP_ADDR port is invalid")
	}
	return nil
}

func validateDatabaseURL(raw string, env Env, allowInsecure bool) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("SURGEFRONT_DATABASE_URL: %w", err)
	}
	if u.Scheme != "postgres" && u.Scheme != "postgresql" {
		return errors.New("SURGEFRONT_DATABASE_URL scheme must be postgres or postgresql")
	}
	if u.Hostname() == "" {
		return errors.New("SURGEFRONT_DATABASE_URL must include a host")
	}
	if u.User == nil || u.User.Username() == "" {
		return errors.New("SURGEFRONT_DATABASE_URL must include a username")
	}
	password, ok := u.User.Password()
	if !ok || password == "" {
		return errors.New("SURGEFRONT_DATABASE_URL must include a password")
	}
	name := strings.Trim(u.Path, "/")
	if name == "" || strings.Contains(name, "/") {
		return errors.New("SURGEFRONT_DATABASE_URL must include a database name")
	}
	if env != EnvProduction {
		return nil
	}
	if isDevPassword(password) {
		return errors.New("SURGEFRONT_DATABASE_URL uses a known development password")
	}
	if allowInsecure {
		return nil
	}
	switch strings.ToLower(u.Query().Get("sslmode")) {
	case "require", "verify-ca", "verify-full":
		return nil
	default:
		return errors.New("production database requires sslmode=require, verify-ca, or verify-full, or SURGEFRONT_INSECURE_DATABASE=true")
	}
}

func validateRedisURL(raw string, env Env, allowInsecure bool) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("SURGEFRONT_REDIS_URL: %w", err)
	}
	if u.Scheme != "redis" && u.Scheme != "rediss" {
		return errors.New("SURGEFRONT_REDIS_URL scheme must be redis or rediss")
	}
	if u.Hostname() == "" {
		return errors.New("SURGEFRONT_REDIS_URL must include a host")
	}
	if u.Path != "" && u.Path != "/" {
		db, err := strconv.Atoi(strings.TrimPrefix(u.Path, "/"))
		if err != nil || db < 0 || db > 15 {
			return errors.New("SURGEFRONT_REDIS_URL database must be an integer from 0 to 15")
		}
	}
	password, hasPassword := "", false
	if u.User != nil {
		password, hasPassword = u.User.Password()
	}
	if hasPassword && isDevPassword(password) && env == EnvProduction {
		return errors.New("SURGEFRONT_REDIS_URL uses a known development password")
	}
	if env != EnvProduction || allowInsecure {
		return nil
	}
	if u.Scheme != "rediss" {
		return errors.New("production redis requires rediss:// or SURGEFRONT_INSECURE_REDIS=true")
	}
	if !hasPassword || password == "" {
		return errors.New("production redis requires a password or SURGEFRONT_INSECURE_REDIS=true")
	}
	return nil
}

func isDevPassword(password string) bool {
	switch strings.ToLower(password) {
	case "surgefront", "password", "postgres", "redis", "admin", "secret", "changeme":
		return true
	default:
		return false
	}
}
