# Backup and recovery

PostgreSQL holds organizations, users, memberships, API keys, upstreams, domains, routes, policies, campaigns, audit logs, and idempotency responses. Redis holds queues, session records, single-use token ids, rate-limit counters, and the YAML `max_admitted` override. Redis is not the configuration database. ElastiCache Serverless for Valkey holds those same keys. Replacing or deleting that cache is the same loss: visitors join again, and PostgreSQL configuration stays.

## Backup

Take a consistent PostgreSQL dump with the client that matches the server major version:

```bash
pg_dump --format=custom --no-owner --file surgefront.dump \
  'postgres://surgefront@postgres:5432/surgefront?sslmode=require'
```

Store the dump outside the Compose volume. A volume snapshot is a second copy, not a substitute for a dump you have restored once in a drill.

Redis append-only mode in Compose reduces loss of the local queue across a process restart. It does not make the queue durable configuration. Do not restore an old Redis dataset over a newer one if PostgreSQL has moved on: the queue scripts tolerate a missing queue by configuring it again, and a stale Redis can revive sessions the database no longer describes.

Copy `SURGEFRONT_TOKEN_KEYS` and `SURGEFRONT_METRICS_TOKEN` into the secret store with the dump. A database restore without the same token keys invalidates admission cookies. Key material is not inside PostgreSQL. The database stores only the SHA-256 of each API key.

## Restore

1. Stop `surgefront serve` so nothing writes during the load.
2. Restore into an empty database:

```bash
createdb surgefront
pg_restore --no-owner --dbname surgefront surgefront.dump
```

3. Start Redis empty, or flush the old queue keys (`sf:q:*`, `sf:rl:*`, and single-use token keys) before serving.
4. Run `surgefront migrate` with the binary you intend to serve. It must match the dump's schema or be a later binary whose new migrations apply cleanly.
5. Start `serve`. Readiness is the signal that PostgreSQL and Redis answer.
6. Visitors with lost Redis sessions join again. Admission cookies signed by a removed key id fail closed.

`docker compose down -v` deletes both volumes. Do that only when the dump is somewhere else.

## Failure behavior

Redis errors fail closed unless the policy says `on_error: open` and production also has `SURGEFRONT_ALLOW_FAIL_OPEN=true`. PostgreSQL errors on the control API fail the request. Readiness returns 503. Liveness stays 200, so an orchestrator does not restart the process only because Redis blipped. Proxy upstream failures are 502 and increment `surgefront_upstream_errors_total`. An upstream that fails its health check stops receiving traffic.

These paths are covered by the Go tests for a closed Redis, a refused PostgreSQL dial, upstream health failure, and two engines sharing one Redis. This document does not claim a timed restore drill was run in the environment that wrote it.
