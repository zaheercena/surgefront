# Security

## Reporting

There is no released version yet. Report a vulnerability privately through GitHub security advisories on [zaheercena/surgefront](https://github.com/zaheercena/surgefront). Do not open a public issue for an unpublished security report.

Include a description, the version or commit, and a way to reproduce the behavior. Omit live credentials.

## Phase 1 posture

The process speaks plain HTTP. Terminate TLS at a load balancer, mesh, or reverse proxy in front of it. The binary does not implement TLS yet.

`SURGEFRONT_ENV` defaults to `production`.

In production:

- PostgreSQL must use `sslmode=require`, `verify-ca`, or `verify-full` unless `SURGEFRONT_INSECURE_DATABASE=true`.
- Redis must use `rediss://` and a password unless `SURGEFRONT_INSECURE_REDIS=true`. ElastiCache Serverless for Valkey uses the same scheme and includes the username: `rediss://user:password@host:6379/0`.
- Passwords `surgefront`, `password`, `postgres`, `redis`, `admin`, `secret`, and `changeme` are rejected even when the insecure flags are set.

`verify-full` is the setting to prefer. `require` is accepted because managed databases often use it with a private network.

The development Compose file uses plaintext database and Redis connections and the password `surgefront`. That configuration only validates when the environment is `development`.

Health and readiness are unauthenticated. They return status and, for liveness, the build version. They do not return dependency error strings, connection strings, or credentials. Do not expose the process port beyond the operator network if version disclosure matters.

The server sets `X-Content-Type-Options`, `X-Frame-Options`, `Referrer-Policy`, and `Cache-Control: no-store`. Control API bodies are limited to 64 KiB and must be `application/json`. Request headers are limited to 64 KiB, and `ReadHeaderTimeout` limits slow header sends.

Startup retries dial failures. Invalid configuration is not retried. The server does not listen until PostgreSQL and Redis have both answered. If either later fails, liveness stays up and readiness returns 503. The process does not fail open.

Migrations take a PostgreSQL advisory lock, run each file in one transaction, and record a checksum. Two migrators cannot apply different versions at the same time. A crashed migration rolls back with the transaction. The database role used by the app is also the migration role in this phase. Split those roles before a production hardening pass.

Credentials belong in the environment or a secret manager. Do not commit them. Logs redact URL userinfo and common secret query parameters, but application code should still avoid putting secrets into error strings.

CI runs `govulncheck`. That does not replace review of changes that accept traffic.

## API keys

There is no user password or browser session. `surgefront apikey create` and `POST /api/v1/api-keys` print the bearer token once. The database stores only the SHA-256 of the full token and an 8-character hex prefix used for lookup. Comparison of the hash is constant time. Revocation sets `revoked_at`. List responses never include the secret.

Scopes are `control:read`, `control:write`, `admission`, and `keys:manage`. `control:write` and `keys:manage` imply `control:read`. A key cannot grant a scope it does not have. Membership roles exist on the table and are not consulted by the API.

Each key is limited to 100 requests per 10 seconds in Redis (`sf:rl:{key id}`). A Redis error on that check returns 503. The limiter fails closed.

`Idempotency-Key` on a POST stores the response, including a newly issued API key secret or admission token, for 24 hours. Treat that table as secret material. Join, leave, and validate are not idempotent.

Unknown hosts and identifiers that belong to another organization return 404. Audit records do not store session ids or secrets. Do not log bearer tokens, session ids, or API key secrets.

`on_error: open` is rejected unless `SURGEFRONT_ALLOW_FAIL_OPEN=true`. The default is fail closed.

## Queue state

The proxy and `POST /api/v1/queue/join` both call the queue engine. A session id is a bearer capability for that Redis record. Do not log it. `GET /api/v1/admission/status` does not consume a single-use token. `POST /api/v1/admission/validate` does.

Redis holds every waiting and admitted session. Treat the Redis network as private. Losing Redis drops the queue. The engine does not keep a second copy in memory. A queue policy fails closed on a Redis error unless that policy sets `on_error: open`. Production also requires `SURGEFRONT_ALLOW_FAIL_OPEN=true` before a file may say that. Fail-open is logged. It is not the default.

The idle sweeper logs queue ids and counts. It does not log session ids.

## Proxy

`SURGEFRONT_PROXY_CONFIG` is operator configuration, not a request. An unknown host is not forwarded. Paths that encode a slash, a backslash, or a NUL, or that clean to a different path, are rejected.

Upstream URLs are absolute `http` or `https` locations with no userinfo and no path. Each dial resolves the name and refuses the connection if any answer is unspecified, multicast, link-local, or in `0.0.0.0/8`. Loopback is refused in production. The dial uses an address from that check. The transport does not honor `HTTP_PROXY`. Production rejects `allow_loopback_upstreams` and `insecure_skip_verify`.

Firewall each origin so only SurgeFront can open it. Trust `X-Forwarded-For` only from SurgeFront. `trusted_proxies` is the list of peers allowed to supply a prior forwarding header. Anyone else contributes only the socket address.

Admission cookies are `sf_session` and `sf_admit`. Both are `HttpOnly` and `SameSite=Lax`, with no `Domain`. `sf_session` is scoped to `/` so the waiting room on the same host receives it. `sf_admit` is scoped to the matched route. `Secure` is always set in production. They are removed from the `Cookie` header before the origin sees the request. The admission token is HMAC-SHA256. `SURGEFRONT_TOKEN_KEYS` is `kid:standard-base64` pairs. Each secret is 32 bytes. The first key signs and every key verifies. Removing a key id invalidates tokens it signed. The proxy still asks Redis whether the session is admitted, so a valid signature does not survive leave or expiry. Single-use tokens are consumed when the admitted request is forwarded, not when the waiting room notices admission. A replay is rejected.

The waiting room is HTML, a status document, and a server-sent event stream under `/__surgefront/`. Those responses do not include the session id or the token. The return path has to be a path on the same host. `POST /__surgefront/wait/leave` is rejected when `Sec-Fetch-Site` is cross-site. The page's content security policy allows scripts and styles from the proxy only. A logo is loaded only from an `https` URL configured by the operator.

Proxy error responses do not include upstream error text. Logs redact URL userinfo. Do not log cookies or tokens.

The proxy does not terminate TLS. A route that streams or upgrades to WebSocket is not cut off by the request timeout. Other proxied requests are.

## Dashboard

`SURGEFRONT_DASHBOARD` serves a static export at `/dashboard` on the same origin as the API. The browser keeps the API key in `sessionStorage` under `sf_api_key` and sends it as `Authorization: Bearer`. It is not a cookie, so a cross-site form cannot attach it. Closing the tab drops it. The page content security policy is `default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'`, with `X-Frame-Options: DENY`. `'unsafe-inline'` is required because the Next.js static export boots from inline scripts. A script injection on that origin can read the key from `sessionStorage`. HTML responses are `Cache-Control: no-store`. The file handler rejects paths that leave the export directory and does not list directories.

Membership roles are stored and shown. They are not consulted for API authorization. The dashboard does not create passwords. A new API key secret is shown once, in the response that created it.

## Metrics

`GET /api/v1/metrics` is Prometheus text. It has no session ids, hosts, tokens, or raw URLs. Set `SURGEFRONT_METRICS_TOKEN` in production and do not publish the path on the public internet. An empty token leaves the endpoint open, and production logs a warning. Queue gauges stop at 256 series.

Access logs replace `/api/v1/queue/status/{sessionID}` with `/api/v1/queue/status/:id`. Trace spans use that same route value.

## Deployment examples

The Terraform module, Kubernetes manifests, and Helm chart do not contain database URLs or token keys. Those belong in Secrets Manager or a Kubernetes Secret created outside the manifests. A public load balancer requires an ACM certificate. Plaintext HTTP is off until `allow_insecure_listener` is set. Task and pod egress is limited to DNS, 443, PostgreSQL, and Redis, plus any extra ports you add. The dashboard files are not in the container image.

## Out of scope

User passwords are not implemented. API clients that are queued still receive 503 JSON. Origin lockdown is an operator firewall rule, not something the binary can enforce on the origin. The YAML proxy does not enforce the PostgreSQL policies, and the waiting room reads the YAML file rather than those rows. The dashboard reads the control API. It does not make the proxy reload database policies. Prometheus, Grafana, and the collector example were not started. The Grafana dashboard file is imported by that example when an operator runs it.
