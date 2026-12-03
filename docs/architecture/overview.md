# Architecture

The request map is in [ARCHITECTURE.md](../../ARCHITECTURE.md).

SurgeFront is a modular monolith. One static binary, `surgefront`, runs `serve`, `migrate`, `org`, `apikey`, `health`, and `version`. PostgreSQL holds identity, the control plane, and idempotency responses. Redis holds the waiting-room queue, single-use token ids, and rate-limit counters. When `SURGEFRONT_PROXY_CONFIG` is set, the same process proxies traffic to origins and enforces the YAML file. Paths under `/api/` stay on the control API and are not proxied. Health and readiness stay unauthenticated.

```text
client
   │
   ▼
edge TLS
   │
   ▼
surgefront serve ──► PostgreSQL 16   durable configuration and identity
        │
        ├──────────► Redis protocol  queue, sessions, single-use token ids
        │
        └──────────► origins         applications, unchanged

GET /api/v1/health   process is running
GET /api/v1/ready    both dependencies answer
```

The process does not terminate TLS. Queue behavior is specified in [queue.md](queue.md). Proxy behavior, including the public waiting room, is specified in [proxy.md](proxy.md). The control and admission API is specified in [api.md](api.md). The management dashboard is specified in [dashboard.md](dashboard.md). Without a proxy file and without `SURGEFRONT_DASHBOARD`, non-API paths return JSON `not_found`.

## Decisions

**One binary.** `cmd/surgefront` dispatches subcommands. The image contains a single static binary, and `surgefront health` is the container health check. Separate `cmd/server` and `cmd/migrate` mains would duplicate startup code.

**Standard-library HTTP routing.** The control API matches paths explicitly. Unknown `/api` routes return JSON and wrong methods return 405. There is no third-party router.

**Environment configuration.** Process settings are `SURGEFRONT_*` variables. The reverse proxy reads the versioned YAML file named by `SURGEFRONT_PROXY_CONFIG`. Organizations, API keys, upstreams, domains, routes, policies, and campaigns live in PostgreSQL. The proxy does not load those rows.

**PostgreSQL 16 and Redis 7.** The Compose file pins those major versions. Tests use PostgreSQL 16 through `embedded-postgres` so `go test` does not need Docker. Queue tests run Lua scripts against `miniredis`, which implements the commands those scripts use. That is not a substitute for a later pass against Redis 7.

**Valkey on AWS.** The complete ECS example uses ElastiCache Serverless for Valkey 8. The client URL stays `rediss://`, with a username and a password, and database 0. The engine does not call `SELECT`. Compose and tests stay on Redis. See [queue.md](queue.md).

**Forward-only migrations.** Files live in `migrations/NNNN_name.up.sql` and are embedded in the binary. Each file runs in one transaction. `schema_migrations` stores the version, name, and SHA-256 of the file bytes. A checksum mismatch, a renamed file, a missing applied file, or a new file older than the newest applied version stops the migrator. `serve` does not migrate. An advisory lock (`pg_try_advisory_lock`) serializes migrators. `BEGIN`, `COMMIT`, `VACUUM`, and `CONCURRENTLY` are rejected because they do not work inside that transaction. Down migrations are not provided; operators move forward with a new file.

**Identity and control plane.** `organizations`, `users`, and `memberships` are the tenant root. A user is global and can belong to several organizations. Roles are `owner`, `administrator`, `operator`, and `viewer`. Password and external-login columns are omitted. The API authenticates with API keys and authorizes with scopes. Membership roles are not consulted. Domains, routes, policies, campaigns, audit logs, and idempotency keys are in migration `0002_control`.

**Production fails closed on datastore transport.** The default environment is production. Plaintext PostgreSQL and Redis are rejected unless the matching insecure flag is set. Known development passwords are rejected in production even then. The server does not open its port until both dependencies connect. Readiness returns 503 when a later probe fails. Liveness does not touch dependencies, so an orchestrator can avoid restarting the process solely because Redis blipped. There is no path that treats a failed dependency as healthy.

**Redis client retries are off.** Startup retries live in `internal/retry` and apply only to dial and ping. Invalid URLs are permanent errors. Later phases must choose retries per operation. Non-idempotent work must not gain a hidden retry.

**Prometheus and OpenTelemetry.** `GET /api/v1/metrics` exposes counters, histograms, and queue gauges for this process. Spans follow W3C `traceparent`. `SURGEFRONT_OTLP_ENDPOINT` exports them as OTLP/HTTP JSON. See [operations](../operations/observability.md).

**Edge TLS.** The process listens for HTTP. Put TLS on the load balancer or an ingress proxy. With a proxy file loaded, the server-wide read and write timeouts are disabled so a stream or WebSocket is not cut off, and each non-stream request uses the file's `request_timeout`. Without a proxy file the server-wide write timeout stays at its default of 30 seconds, capped at 5 minutes.

## Consistency

| Guarantee | What it means |
| --- | --- |
| Migration atomicity | One file commits entirely or not at all, on PostgreSQL, which rolls back DDL with the transaction. |
| Single migrator | The advisory lock is held for the whole run. A second migrator waits up to 60 seconds and then fails. |
| Checksums | Applied SQL must match the binary. Silent edits are refused. |
| Startup | Transient connection errors retry with full jitter. Context cancellation stops the retry. |
| Readiness | Checks run in parallel under `SURGEFRONT_READINESS_TIMEOUT`. One failure fails the probe. An empty checker list is not ready. |
| Queue ordering | Strict among clients of one queue slot. Keys for one queue share a hash tag. See [queue.md](queue.md). |

## Dependency outage

| Event | Behavior |
| --- | --- |
| PostgreSQL or Redis is down at start | `serve` retries, then exits non-zero if the budget is spent. It has not listened yet. |
| PostgreSQL or Redis fails later | The process stays up. `/api/v1/health` returns 200. `/api/v1/ready` returns 503. Queue operations return the Redis error and do not admit from memory. A proxy queue policy returns 503 unless that policy is explicitly fail-open. |
| Migration lock is held | The waiter retries for 60 seconds, then exits with an error. |
| Migration statement fails | The transaction rolls back. The version is not recorded. Fix the new file and run `migrate` again. |
