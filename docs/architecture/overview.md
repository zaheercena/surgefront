# Architecture

SurgeFront is a modular monolith. One static binary, `surgefront`, runs the commands `serve`, `migrate`, `health`, and `version`. PostgreSQL holds durable state. Redis holds the waiting-room queue. The queue is a library inside the process. HTTP still exposes only health and readiness.

```text
operator
   │
   ▼
surgefront serve ──► PostgreSQL 16   durable configuration and identity
        │
        └──────────► Redis 7         ephemeral queue and session state

GET /api/v1/health   process is running
GET /api/v1/ready    both dependencies answer
```

The intended production path is edge TLS and filtering, then this process, then origin applications. The process does not terminate TLS and does not proxy. Queue behavior is specified in [queue.md](queue.md).

## Decisions

**One binary.** `cmd/surgefront` dispatches subcommands. The image contains a single static binary, and `surgefront health` is the container health check. Separate `cmd/server` and `cmd/migrate` mains would duplicate startup code.

**Standard-library HTTP routing.** Two routes do not justify a router dependency. The handler matches paths explicitly so unknown routes return JSON and wrong methods return 405. A router can be introduced when the control API exists.

**Environment configuration.** Process settings are `SURGEFRONT_*` variables. The versioned proxy YAML schema belongs with the proxy, when route matching and upstream allowlists are real.

**PostgreSQL 16 and Redis 7.** The Compose file pins those major versions. Tests use PostgreSQL 16 through `embedded-postgres` so `go test` does not need Docker. Queue tests run Lua scripts against `miniredis`, which implements the commands those scripts use. That is not a substitute for a later pass against Redis 7.

**Forward-only migrations.** Files live in `migrations/NNNN_name.up.sql` and are embedded in the binary. Each file runs in one transaction. `schema_migrations` stores the version, name, and SHA-256 of the file bytes. A checksum mismatch, a renamed file, a missing applied file, or a new file older than the newest applied version stops the migrator. `serve` does not migrate. An advisory lock (`pg_try_advisory_lock`) serializes migrators. `BEGIN`, `COMMIT`, `VACUUM`, and `CONCURRENTLY` are rejected because they do not work inside that transaction. Down migrations are not provided; operators move forward with a new file.

**Identity tables now.** `organizations`, `users`, and `memberships` exist so later tenant-owned tables have a stable root. A user is global and can belong to several organizations. Roles are `owner`, `administrator`, `operator`, and `viewer`. Password and external-login columns are omitted until authentication is designed. Domains, routes, policies, and campaigns are omitted until the components that use them exist.

**Production fails closed on datastore transport.** The default environment is production. Plaintext PostgreSQL and Redis are rejected unless the matching insecure flag is set. Known development passwords are rejected in production even then. The server does not open its port until both dependencies connect. Readiness returns 503 when a later probe fails. Liveness does not touch dependencies, so an orchestrator can avoid restarting the process solely because Redis blipped. There is no path that treats a failed dependency as healthy.

**Redis client retries are off.** Startup retries live in `internal/retry` and apply only to dial and ping. Invalid URLs are permanent errors. Later phases must choose retries per operation. Non-idempotent work must not gain a hidden retry.

**No metrics client yet.** Prometheus and OpenTelemetry arrive with traffic that produces real series. Empty counters would imply a product surface that does not exist.

**Edge TLS.** The process listens for HTTP. Put TLS on the load balancer or an ingress proxy. Long-lived responses such as server-sent events will need a write-timeout exception; the server-wide write timeout is 30 seconds and is capped at 5 minutes.

## Consistency

| Guarantee | What it means |
| --- | --- |
| Migration atomicity | One file commits entirely or not at all, on PostgreSQL, which rolls back DDL with the transaction. |
| Single migrator | The advisory lock is held for the whole run. A second migrator waits up to 60 seconds and then fails. |
| Checksums | Applied SQL must match the binary. Silent edits are refused. |
| Startup | Transient connection errors retry with full jitter. Context cancellation stops the retry. |
| Readiness | Checks run in parallel under `SURGEFRONT_READINESS_TIMEOUT`. One failure fails the probe. An empty checker list is not ready. |
| Queue ordering | Strict among clients of one Redis primary. See [queue.md](queue.md). |

## Dependency outage

| Event | Behavior |
| --- | --- |
| PostgreSQL or Redis is down at start | `serve` retries, then exits non-zero if the budget is spent. It has not listened yet. |
| PostgreSQL or Redis fails later | The process stays up. `/api/v1/health` returns 200. `/api/v1/ready` returns 503. Queue operations return the Redis error and do not admit from memory. |
| Migration lock is held | The waiter retries for 60 seconds, then exits with an error. |
| Migration statement fails | The transaction rolls back. The version is not recorded. Fix the new file and run `migrate` again. |
