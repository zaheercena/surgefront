# Security

## Reporting

There is no released version yet. Report a vulnerability privately through GitHub security advisories on [zaheercena/surgefront](https://github.com/zaheercena/surgefront). Do not open a public issue for an unpublished security report.

Include a description, the version or commit, and a way to reproduce the behavior. Omit live credentials.

## Phase 1 posture

The process speaks plain HTTP. Terminate TLS at a load balancer, mesh, or reverse proxy in front of it. The binary does not implement TLS yet.

`SURGEFRONT_ENV` defaults to `production`.

In production:

- PostgreSQL must use `sslmode=require`, `verify-ca`, or `verify-full` unless `SURGEFRONT_INSECURE_DATABASE=true`.
- Redis must use `rediss://` and a password unless `SURGEFRONT_INSECURE_REDIS=true`.
- Passwords `surgefront`, `password`, `postgres`, `redis`, `admin`, `secret`, and `changeme` are rejected even when the insecure flags are set.

`verify-full` is the setting to prefer. `require` is accepted because managed databases often use it with a private network.

The development Compose file uses plaintext database and Redis connections and the password `surgefront`. That configuration only validates when the environment is `development`.

Health and readiness are unauthenticated. They return status and, for liveness, the build version. They do not return dependency error strings, connection strings, or credentials. Do not expose the process port beyond the operator network if version disclosure matters.

The server sets `X-Content-Type-Options`, `X-Frame-Options`, `Referrer-Policy`, and `Cache-Control: no-store`. It does not read request bodies yet, so a body-size limit arrives with the first handler that does. Request headers are limited to 64 KiB, and `ReadHeaderTimeout` limits slow header sends.

Startup retries dial failures. Invalid configuration is not retried. The server does not listen until PostgreSQL and Redis have both answered. If either later fails, liveness stays up and readiness returns 503. The process does not fail open.

Migrations take a PostgreSQL advisory lock, run each file in one transaction, and record a checksum. Two migrators cannot apply different versions at the same time. A crashed migration rolls back with the transaction. The database role used by the app is also the migration role in this phase. Split those roles before a production hardening pass.

Credentials belong in the environment or a secret manager. Do not commit them. Logs redact URL userinfo and common secret query parameters, but application code should still avoid putting secrets into error strings.

CI runs `govulncheck`. That does not replace review of changes that accept traffic.

## Queue state

Queue operations live in the process. The HTTP server does not expose join, status, leave, or admission. Do not add those routes without authentication. A session id is a bearer capability for the queue record in Redis. The id is not a signed admission token, and the proxy cannot check it offline.

Redis holds every waiting and admitted session. Treat the Redis network as private. Losing Redis drops the queue. The engine does not keep a second copy in memory and does not admit when a Redis command fails.

The idle sweeper logs queue ids and counts. It does not log session ids.

## Out of scope for this phase

Authentication, authorization, signed admission tokens, proxy SSRF controls, and origin lockdown are not implemented because the proxy and control API are not implemented. Do not treat this process as a traffic filter.
