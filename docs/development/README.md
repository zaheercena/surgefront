# Development

## Layout

```text
cmd/surgefront/          binary entrypoint
internal/config/         SURGEFRONT_* configuration
internal/logging/        slog setup and redaction
internal/retry/          startup retries
internal/storage/        PostgreSQL and Redis clients
internal/queue/          Redis-backed waiting-room engine
internal/admission/      HMAC admission tokens and single-use checks
internal/proxy/          reverse proxy, public waiting room, and upstream dial checks
internal/control/        PostgreSQL control plane and admission decisions
internal/migrate/        checksummed SQL runner
internal/api/            HTTP API, health, readiness, and dashboard files
api/                     embedded OpenAPI document
web/                     Next.js dashboard. `npm run build` writes `web/out`
internal/server/         listen and graceful shutdown
internal/app/            wires a command together
internal/cli/            command dispatch
migrations/              SQL files embedded in the binary
sdk/go/                  Go client for the control API
sdk/js/                  JavaScript client for the control API
examples/                proxy file and admission programs
deploy/                  ECS Terraform, Kubernetes, Helm, and observability examples
```

## Tests

```bash
go test ./...
go test -race ./...
go vet ./...
```

Database tests start PostgreSQL 16 with `embedded-postgres`. The first run downloads binaries into `$TMPDIR/surgefront-embedded-postgres`. Redis and queue tests use `miniredis`, including the Lua scripts that mutate queue state. Neither test needs a Docker daemon. `miniredis` is not Redis 7. A failure that appears only on Redis 7 will not show up here.

Packages that need PostgreSQL start one server for the package and stop it when the package finishes. `go test ./...` can start the migration package and the app package at the same time. They use different ports and share the binary cache through a file lock.

## Host process

Publish PostgreSQL and Redis on localhost, or use the ports from Compose after that stack has been shown to work. Then:

```bash
export SURGEFRONT_ENV=development
export SURGEFRONT_HTTP_ADDR=:8080
export SURGEFRONT_DATABASE_URL='postgres://surgefront:surgefront@127.0.0.1:5432/surgefront?sslmode=disable'
export SURGEFRONT_REDIS_URL='redis://127.0.0.1:6379/0'
export SURGEFRONT_LOG_LEVEL=info
export SURGEFRONT_LOG_FORMAT=json

go run ./cmd/surgefront migrate
go run ./cmd/surgefront serve
```

In another shell:

```bash
curl -fsS http://127.0.0.1:8080/api/v1/health
curl -fsS http://127.0.0.1:8080/api/v1/ready
go run ./cmd/surgefront health
go run ./cmd/surgefront health --ready
```

Do not point Compose at these localhost URLs. Containers must use the service names `postgres` and `redis`.

## Configuration

Unset variables use the default. An empty value is an error. The default environment is `production`.

| Variable | Default | Notes |
| --- | --- | --- |
| `SURGEFRONT_ENV` | `production` | `development` or `production` |
| `SURGEFRONT_HTTP_ADDR` | `:8080` | host:port, or `:port` |
| `SURGEFRONT_SHUTDOWN_TIMEOUT` | `15s` | at most `2m` |
| `SURGEFRONT_READ_HEADER_TIMEOUT` | `5s` | at most `1m` |
| `SURGEFRONT_READ_TIMEOUT` | `30s` | must cover the header timeout, at most `5m` |
| `SURGEFRONT_WRITE_TIMEOUT` | `30s` | at most `5m` |
| `SURGEFRONT_IDLE_TIMEOUT` | `60s` | at most `10m` |
| `SURGEFRONT_DATABASE_URL` | required to serve or migrate | `postgres://` or `postgresql://`, with user, password, and database |
| `SURGEFRONT_DATABASE_MAX_CONNS` | `10` | 1–1000 |
| `SURGEFRONT_DATABASE_MIN_CONNS` | `0` | not above max |
| `SURGEFRONT_DATABASE_CONNECT_TIMEOUT` | `5s` | |
| `SURGEFRONT_DATABASE_MAX_CONN_LIFETIME` | `30m` | |
| `SURGEFRONT_DATABASE_MAX_CONN_IDLE_TIME` | `5m` | |
| `SURGEFRONT_INSECURE_DATABASE` | `false` | allow non-TLS PostgreSQL in production |
| `SURGEFRONT_REDIS_URL` | required to serve | `redis://` or `rediss://`, database 0–15 |
| `SURGEFRONT_REDIS_DIAL_TIMEOUT` | `5s` | |
| `SURGEFRONT_REDIS_READ_TIMEOUT` | `3s` | |
| `SURGEFRONT_REDIS_WRITE_TIMEOUT` | `3s` | |
| `SURGEFRONT_REDIS_POOL_SIZE` | `20` | 1–1000 |
| `SURGEFRONT_INSECURE_REDIS` | `false` | allow plaintext Redis without a password in production |
| `SURGEFRONT_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |
| `SURGEFRONT_LOG_FORMAT` | `json` | `json` or `text` |
| `SURGEFRONT_STARTUP_ATTEMPTS` | `10` | 1–100 |
| `SURGEFRONT_STARTUP_BACKOFF` | `200ms` | |
| `SURGEFRONT_STARTUP_BACKOFF_MAX` | `5s` | must be at least the initial backoff |
| `SURGEFRONT_READINESS_TIMEOUT` | `2s` | at most `30s` |
| `SURGEFRONT_QUEUE_CLEANUP_INTERVAL` | `30s` | `0` disables the idle sweeper, otherwise `1s` to `10m` |
| `SURGEFRONT_PROXY_CONFIG` | unset | path to a proxy YAML file. Unset means non-API paths are `not_found`. `/api/` stays on the control API |
| `SURGEFRONT_DASHBOARD` | unset | absolute directory of the dashboard export (`web/out`). Unset leaves `/dashboard` unserved. A missing directory stops `serve` |
| `SURGEFRONT_METRICS_TOKEN` | unset | bearer token for `GET /api/v1/metrics`. Unset leaves the endpoint open. 16–200 characters, no spaces. Production logs a warning when it is unset |
| `SURGEFRONT_ADMISSION_TOKEN` | unset | bearer token for reading and changing a queue's `max_admitted`. Unset leaves those routes `404`. 16–200 characters, no spaces |
| `SURGEFRONT_OTLP_ENDPOINT` | unset | `http` or `https` origin of an OpenTelemetry collector. Spans are posted to `{endpoint}/v1/traces`. Unset keeps trace ids in logs only |
| `SURGEFRONT_TOKEN_KEYS` | unset | comma-separated `kid:standard-base64` secrets, 32 bytes each. The first key signs |
| `SURGEFRONT_ALLOW_FAIL_OPEN` | `false` | production also requires this before a policy may set `on_error: open` |

Durations use Go's `time.ParseDuration` syntax (`500ms`, `5s`, `30m`).

Production database URLs must set `sslmode` to `require`, `verify-ca`, or `verify-full`. Production Redis URLs must use `rediss` and a password. The insecure flags skip those transport checks. They do not allow the development passwords listed in `SECURITY.md`.

URL userinfo must be percent-encoded when the password contains reserved characters.

## Migrations

The next file is `migrations/0003_something.up.sql`. `0001_identity` and `0002_control` are already applied by current binaries. Use four digits, then a lowercase name of letters, digits, and underscores. Keep statements free of transaction control. Dollar quotes are the way to write function bodies. PostgreSQL `CHECK` constraints cannot contain subqueries.

`surgefront migrate` embeds whatever SQL was compiled into that binary. A database migrated by a newer binary can refuse an older binary when a checksum or a later version does not match.

## Logging

Logs go to stderr. JSON is the default. Each request gets `X-Request-ID`. Inbound IDs are kept when they are 8–128 characters from `A-Z`, `a-z`, `0-9`, `.`, `_`, and `-`. Anything else is replaced. Successful health and readiness probes are logged at debug so orchestrator polls do not fill the log. Failures are logged at warn, and the client still receives only `ok` or `unavailable`.

## Exit codes

| Code | Meaning |
| --- | --- |
| 0 | Success |
| 1 | Configuration, connection, migration, or health-check failure |
| 2 | Usage error |
