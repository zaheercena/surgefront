# Reverse proxy

`serve` loads a proxy when `SURGEFRONT_PROXY_CONFIG` points at a YAML file. Without that variable, paths outside `/api/` are `not_found`. The control and admission API is always available under `/api/` and is specified in [api.md](api.md). The proxy does not read PostgreSQL policies, domains, or campaigns.

`/api/v1/health` and `/api/v1/ready` stay on the process even when a proxy file is loaded, on any `Host`. Orchestrators can probe by IP. Every path that does not start with `/api/` is routed by the file.

The proxy does not terminate TLS. Put TLS on the load balancer in front of it. It also does not follow redirects from an origin.

## Schema

The file is one YAML document, `version: 1`. Unknown fields are rejected.

```yaml
version: 1
request_timeout: 60s
response_header_timeout: 30s
dial_timeout: 5s
trusted_proxies:
  - 10.0.0.0/8
upstreams:
  - name: shop
    url: https://origin.internal
    health_path: /healthz
    health_interval: 10s
    request_headers:
      set:
        X-From: surgefront
    response_headers:
      remove: [X-Origin-Internal]
policies:
  - name: public
    action: bypass
  - name: checkout
    action: queue
    discipline: fifo
    capacity: 10000
    admission_count: 20
    admission_window: 1s
    max_admitted: 500
    session_ttl: 10m
    admission_ttl: 2m
    token_ttl: 2m
    replay: session
    overflow: reject
    on_error: closed
domains:
  - host: shop.example.com
    upstream: shop
    default_policy: public
    routes:
      - path: /checkout
        match: prefix
        policy: checkout
      - path: /stream
        match: exact
        policy: public
        stream: true
```

Timeouts default to 60s for a request, 30s for response headers, and 5s for dial. A request timeout is between 1s and 5m. `stream: true` clears the per-request deadline so a download or server-sent event can outlive it. A WebSocket upgrade is treated the same way. A route that is not marked `stream` is cut off at `request_timeout`.

When a proxy file is loaded, the server-wide read and write timeouts are turned off so a stream is not also cut by the 30s server deadline. `ReadHeaderTimeout` still applies. Without a proxy file those server timeouts stay as configured.

## Upstreams

An upstream URL is absolute `http` or `https`, with no userinfo, path, query, or fragment. The proxy dials that host itself. `HTTP_PROXY` is ignored.

Every dial resolves the name again. If any returned address is disallowed, the dial fails. The connection uses one of the addresses that was checked, so a later answer cannot swap in a different address.

Always rejected: unspecified, multicast, link-local (including `169.254.169.254`), and `0.0.0.0/8`. Loopback is rejected unless `allow_loopback_upstreams: true`, and that flag is rejected when `SURGEFRONT_ENV=production`. Private addresses such as RFC 1918 are allowed, because an origin in the same network is a normal deployment. `insecure_skip_verify` is also rejected in production. TLS is at least 1.2, and the server name is the hostname from the URL.

An optional `health_path` is probed before traffic and then on `health_interval` (default 10s, from 1s to 1m). Only a 2xx response is healthy. A redirect counts as down. A down upstream returns `503 upstream_unavailable` and is not contacted for that request. A failed first probe does not stop `serve`.

## Routes

Hosts are exact names, lowercase, with no wildcard and no port. The request host has its port stripped. An unknown host returns `421 unknown_host` and is not forwarded.

A path is rejected (`400`) when it contains `\`, NUL, `%2f`, `%5c`, or `%00`, or when decoding and cleaning it would change more than a single trailing slash. `/checkout/` matches `/checkout`. `/checkout/../admin` does not.

`match` is `exact` or `prefix` (the default). A prefix matches the path itself or a path under `prefix + "/"`. `/checkout` does not match `/checkout-evil`. Prefix `/` matches every path.

Exact beats prefix. A longer path beats a shorter one. The earlier route wins a remaining tie. An empty method list matches every method. A method that misses one route falls through to the next; it is not a rejection by itself.

A policy is skipped when `enabled` is false, or when `now` is before `active_from` or at or after `active_until` (`active_from` is inclusive, `active_until` is exclusive, both RFC3339). The domain `default_policy` is the fallback and matches `/` as a prefix. If nothing matches, the answer is `403 no_route`. There is no implicit bypass.

## Policies

`bypass` forwards. `reject` returns `403`. `queue` uses the Phase 2 engine. The policy name is the queue id. Queue fields are allowed only on a queue policy. `overflow` is `reject`. `replay` is `session` (reusable until the admission expires) or `single_use`. `on_error` is `closed` by default.

Priority is fixed on the policy. A client cannot choose it. A FIFO policy must use priority 0. `campaign` is copied into the token; an empty value uses the policy name. The YAML file has no campaign table. Campaign rows in PostgreSQL are enforced only by the admission API, which lets a caller pass a priority bounded by the stored policy.

`token_ttl` defaults to `admission_ttl` and must not be longer than it.

A queue policy configures its queue in Redis when the proxy is built. A queue policy also requires `SURGEFRONT_TOKEN_KEYS`.

`max_admitted` is how many visitors may hold an admission at once. Change it without a restart when `SURGEFRONT_ADMISSION_TOKEN` is set:

```bash
curl -fsS -H "Authorization: Bearer $SURGEFRONT_ADMISSION_TOKEN" \
  https://shop.example.com/api/v1/proxy/queues/checkout
curl -fsS -X PUT -H "Authorization: Bearer $SURGEFRONT_ADMISSION_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"max_admitted":100}' \
  https://shop.example.com/api/v1/proxy/queues/checkout
```

The path is the policy `name`. The token is 16–200 characters with no spaces. When the variable is unset, those routes answer `404`. A missing or wrong token is `401`. The value must be from 1 to 1000000. It is stored in Redis, so a restart keeps it instead of returning to the number in the file. Raising the cap admits more visitors on the next decision. Lowering it does not take an admission away from someone who already has one.

## Admission

A visitor without a usable admission cookie joins the queue. The session id comes from the `sf_session` cookie, or a new id is minted. The same waiting or admitted id joins again and does not change priority. A left or expired id is replaced with a new id at the tail.

If the visitor is not yet admitted, the request asks Redis to admit one session. The token bucket starts full, so a lone visitor is admitted on the first request when a slot is free. A background loop also admits at the configured rate, sharing that same bucket, so the line moves between polls.

Still waiting, and the client did not ask for HTML: `503` with `Retry-After: 2`. The JSON body is `error.code = queued` plus `queue.state`, `position`, `waiting_ahead`, `estimate_known`, and `estimated_wait_ms` when the estimate exists. It does not contain the session id. WebSocket and streaming routes use this response as well.

A browser request, one whose `Accept` contains `text/html`, receives `303` to the waiting room instead of that JSON body. See [Waiting room](#waiting-room).

Admitted: the proxy sets `sf_admit` to an HMAC-SHA256 token and forwards. `single_use` records the token id in Redis (`SET NX`) before the forward. A second presentation is `403 replayed` and does not join again. The waiting room does not consume a single-use token. The request that returns to the origin does.

`sf_session` and `sf_admit` are `HttpOnly`, `SameSite=Lax`, and host-only (no `Domain`). `sf_session` uses `Path=/` so the waiting room on the same host receives it. `sf_admit` uses the matched route as its path. `Secure` is always set in production. In development it is set only when the external scheme is `https`. Both cookies are stripped before the request reaches the origin. The token is not copied onto an upstream header.

The token is `kid.base64url(payload).base64url(hmac)`. The MAC covers `kid + "." + base64url(payload)`, not the decoded JSON. Claims are `v`, `jti`, `sid`, `qid`, `host`, `route`, `match`, `cmp`, `iat`, and `exp`. Verification checks the signature, version 1, required fields, and a 30 second clock skew. It also checks that the host, route, match kind, and session cookie are the ones in the token, and that Redis still says the session is admitted. A signature does not survive a `Leave` or an expiry. Drop a key id from `SURGEFRONT_TOKEN_KEYS` and tokens it signed stop verifying. The first key signs; every listed key verifies. Each secret is 32 bytes of standard base64.

`ErrFull` is `503 queue_full`. A Redis error is `503 unavailable` and is not forwarded. The exception is a policy with `on_error: open` and a dependency failure (not a full queue, a bad token, or a replay). That request is forwarded and a warning is logged. Production rejects `on_error: open` unless `SURGEFRONT_ALLOW_FAIL_OPEN=true`. Fail-open is off unless both are set. There is no second queue in memory.

## Waiting room

`/__surgefront/` is reserved. Those paths are served by the proxy and are never forwarded.

The room is `GET /__surgefront/wait?target=<path>`. `target` must be a canonical path on this host that selects a queue policy. Absolute URLs, scheme-relative URLs, and the reserved prefix are rejected. A non-GET route is selected with `method=POST` (or another standard method) in the query. The browser still returns with GET.

The page shows the domain title, message, optional logo, queue position, estimated wait, and a progress bar. A queue policy's `waiting_message` replaces the domain message when it is set. Colors and copy come from the proxy file:

```yaml
waiting_room:
  title: Launch line
  message: Keep this page open.
  logo_url: https://cdn.example/logo.png
  primary_color: "#102033"
  secondary_color: "#F4F7FB"
  text_color: "#102033"
```

Colors are `#RRGGBB`. Text on the background, and the primary color on the background, must each contrast at least 4.5:1. The primary color is also the button background, with the page background used as its label. `logo_url` is an `https` URL with no userinfo. Omit `waiting_room` and the page uses the built-in title, message, and colors. The PostgreSQL control API does not serve this page.

Updates use `GET /__surgefront/wait/events` (server-sent events). The stream sends a status snapshot every 2 seconds and closes after 2 minutes so the browser reconnects. If the stream fails, the page polls `GET /__surgefront/wait/status` no faster than every 2 seconds and no slower than every 10 seconds. With JavaScript disabled, the waiting page reloads every 5 seconds. Opening the page again with the same cookie resumes the same place in line.

When the session is admitted, the proxy sets `sf_admit` and redirects the browser to `target`. The proxy checks that next request the same way it checks any other request. The page does not decide admission. `POST /__surgefront/wait/leave` removes the session. A browser that sends `Sec-Fetch-Site: cross-site` is rejected. The HTML, the event stream, and the status JSON do not include the session id or the token.

The page sets `Content-Security-Policy` so scripts and styles come from this host, images come from `https` only when a logo is configured, and the page cannot be framed.

## Forwarding

The origin sees the upstream host, not the client's `Host`. Operator request headers are applied, then `X-Forwarded-For`, `X-Forwarded-Host`, and `X-Forwarded-Proto` are set and cannot be overridden by the file. Hop-by-hop names cannot be rewritten. Header values cannot contain CR or LF.

An untrusted peer contributes only its own address to `X-Forwarded-For`. A peer whose address is inside `trusted_proxies` may append that address to a prior `X-Forwarded-For` of at most 512 characters. `X-Forwarded-Proto` is `https` when the connection to SurgeFront is TLS. Otherwise a trusted peer may pass `http` or `https`, and anything else becomes `http`. `CONNECT` is rejected by the standard library proxy.

Upstream failures are logged with redacted error text and returned to the client as `502 bad_gateway`. Cookies and tokens are not logged.

## Origin lockdown

Firewall each origin so only SurgeFront can reach it. Trust `X-Forwarded-For` only from SurgeFront. A client that can open the origin directly bypasses admission.
