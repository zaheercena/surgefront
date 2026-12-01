# Security review

This review covers the process as of the production-hardening pass: API keys, the proxy, the queue, the waiting room, the dashboard, and metrics. It is a code review plus the tests named below. It is not a third-party audit.

## Findings fixed here

Access logs included the raw path `/api/v1/queue/status/{sessionID}`. A session id is a bearer for that queue record. The log path is now `/api/v1/queue/status/:id`. Trace span route attributes use the same redaction. The test is `TestSessionPathIsRedactedAndTraced`.

`GET /api/v1/metrics` is operational data. Production now warns when `SURGEFRONT_METRICS_TOKEN` is unset. A configured token is compared as a SHA-256 digest with `subtle.ConstantTimeCompare`.

## Checked and left as designed

API keys are stored as SHA-256. The secret is returned once. Scopes are enforced on the server. Membership roles are stored and are not consulted. A key cannot grant a scope it does not have. Cross-tenant ids return 404.

Admission tokens are HMAC-SHA256. Cookies are `HttpOnly` and `SameSite=Lax`, with `Secure` in production. The proxy strips them before the origin. Single-use tokens are consumed on the forwarded request. A replay is rejected.

Upstream URLs reject userinfo, paths, and literal link-local, loopback, and metadata addresses. The dialer checks the resolved address again. Host headers that do not match a configured domain are 421. Paths such as `/a/../admin` are rejected.

Redis and PostgreSQL failures fail closed unless `on_error: open` is set and `SURGEFRONT_ALLOW_FAIL_OPEN=true`. Two engines sharing Redis cannot admit the same session twice or pass `max_admitted`. See `TestTwoClientsShareAdmission` and `TestTwoEnginesRespectAdmissionCap`.

The dashboard keeps the API key in `sessionStorage`, not a cookie. Its content security policy allows `'unsafe-inline'` because the Next.js export boots from inline scripts. A script injection on that origin can read the key. HTML is `Cache-Control: no-store` and `X-Frame-Options: DENY`. The file server rejects paths outside the export directory.

The waiting room does not return the session id. Leave rejects a cross-site `Sec-Fetch-Site`.

Request body size for the control API is capped. Idempotency keys replay the stored response, which can contain a new API key secret for 24 hours. Treat that table as secret.

## Residual risk

There is no user password store, so a stolen API key is the whole credential until it is revoked. Metrics without a token are readable by anyone who can reach the port. Queue depth is not a secret, and it is still operational intelligence. The dashboard inline-script policy remains. Origin lockdown is still a firewall rule. The YAML proxy does not enforce PostgreSQL policies.

Dependency review is `go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...` in CI. The dashboard's Next.js build reports PostCSS advisories in the compiler. Those apply when CSS is built, not when a visitor loads the static files.
