# Control and admission API

`serve` always mounts this API. A request whose path starts with `/api/` is handled here, including when `SURGEFRONT_PROXY_CONFIG` is set. The YAML reverse proxy does not read these rows and does not enforce them. `GET /api/v1/metrics` is Prometheus text for this process. It does not use an API key. When `SURGEFRONT_METRICS_TOKEN` is set, the request must send that value as a bearer token. Labels do not include session ids, hosts, or secrets. Admission rate is `rate(surgefront_requests_admitted_total[5m])`. Queue gauges keep at most 256 queue ids.

`GET /api/v1/openapi.yaml` is the OpenAPI 3 document. It is unauthenticated, as are `GET /api/v1/health` and `GET /api/v1/ready`.

## Authentication

There is no user password and no browser session. Bootstrap is the CLI, after `surgefront migrate`:

```bash
surgefront org create --name "Shop" --slug shop
surgefront apikey create --org shop --name admin --scopes control:write,admission,keys:manage
```

Both commands print one JSON object on stdout. `apikey create` includes `secret` once. The database stores SHA-256 of the full token. Later requests send `Authorization: Bearer <secret>`. A missing or revoked key is 401 with `WWW-Authenticate: Bearer`. A known key without the required scope is 403.

Scopes:

| Scope | Allows |
| --- | --- |
| `control:read` | List and read upstreams, domains, routes, policies, campaigns, campaign activity, queue snapshots, members, and audit logs |
| `control:write` | Create and edit those records, including campaign activate and deactivate. Implies `control:read` |
| `admission` | Queue join, status, leave, and admission validate and status |
| `keys:manage` | Create and revoke API keys. Implies `control:read` |

A key cannot grant a scope it does not itself have. Membership roles stay on the table and are not consulted.

Each key is limited to 100 requests in a 10 second Redis window. Over the limit is 429 with `Retry-After`. A Redis error on the limiter is 503.

## Records

Hosts are globally unique, lowercase, and have no port or trailing dot. An unknown host and an id that belongs to another organization both return 404. A disabled domain is 404.

Upstream URLs are absolute `http` or `https` with no userinfo, path, query, or fragment. Literal loopback, link-local, multicast, unspecified, and `0.0.0.0/8` addresses are rejected. A hostname is stored. The proxy still checks DNS when it dials. There is no `insecure_skip_verify` column.

A policy action is `bypass`, `reject`, or `queue`. Queue discipline and `max_priority` cannot change after create. The action cannot change. The policy UUID is the Redis queue id. `on_error: open` is stored only when `SURGEFRONT_ALLOW_FAIL_OPEN=true`. Otherwise that value is rejected. Deactivating a policy stops new selection. It does not delete the Redis queue or evict sessions.

Campaigns are `draft`, `active`, or `inactive`. Activate is refused when `ends_at` is already past. Deactivate is refused while the campaign is still a draft. An active campaign cannot be deleted. Deactivate stops new selection and does not delete the Redis queue.

List endpoints take `limit` (default 50, maximum 100) and `cursor`. Order is `created_at` descending, then id descending. Filters are `name` on upstreams and policies, `host` on domains, and `status` on campaigns.

POST endpoints accept `Idempotency-Key`, 8–128 characters from `A–Z`, `a–z`, `0–9`, `_`, and `-`. The same key and body replay the stored response for 24 hours. A different body is 409. That stored response can contain a new API key secret. Queue join, leave, and validate are not idempotent. Retry those with the same `session_id`.

## Precedence

For one host, path, and method:

1. An active in-window campaign bound to the matching route overrides that route.
2. Otherwise the route policy is used when it is active.
3. An active in-window campaign bound only to the domain overrides the domain default. An explicit route such as `/health` still wins over that domain campaign.
4. Otherwise the domain default policy is used when it is active.

Exact beats prefix. A longer path beats a shorter one. A lower position, then a lower route id, breaks a remaining tie. Among several live campaigns on the same target, the later `starts_at` wins, then the lower campaign id. Inactive policies and inactive or out-of-window campaigns are skipped. No match is 403 `rejected`.

## Admission

`POST /api/v1/queue/join` takes `host`, `path`, `method`, optional `session_id`, and optional `priority`. An empty path is `/`. An empty method is `GET`.

| Outcome | Status | `decision` |
| --- | --- | --- |
| Bypass | 200 | `bypass` |
| Reject, or no matching policy | 403 | `rejected` |
| Admitted | 200 | `admitted`, with `token` and `session_id` |
| Waiting | 202 | `queued` |
| Queue full, expired, or closed | 503 | |
| Redis or token-key failure, fail closed | 503 | `unavailable` |
| Redis failure and the policy is fail-open | 200 | `fail_open` |

A caller may pass `priority`. FIFO must be 0. An omitted priority uses the policy default. The value cannot exceed the policy maximum. This differs from the YAML proxy, where priority is fixed on the policy.

`single_use` is consumed by `POST /api/v1/admission/validate`, not by join. A second validate of that token is 403 `replayed`. `GET /api/v1/admission/status` and `GET /api/v1/queue/status/{sessionID}` do not consume the token. Session ids are bearer capabilities. Activity, audit, and queue-snapshot responses do not include them.

## Principal, queues, and members

`GET /api/v1/principal` accepts any authenticated key. The body is `key_id`, `organization_id`, `name`, `prefix`, and the stored `scopes`. It does not expand implied scopes and does not return the secret. A missing or revoked key is 401.

`GET /api/v1/queues` requires `control:read`. It lists queue policies for the organization, at most 100, and reads each Redis queue. The body is `{ "data": [ { "policy_id", "name", "waiting", "admitted", "configured" } ] }`. `configured: false` means that policy has no Redis queue yet. Those counts are zero because nothing has joined, not because a metric was invented. A Redis error on a configured queue fails the request. Session ids are omitted.

`GET /api/v1/members` requires `control:read`. `POST /api/v1/members` and `PUT` or `DELETE /api/v1/members/{id}` require `control:write`. A member is an email, a display name, and a role of `owner`, `administrator`, `operator`, or `viewer`. Creating a member reuses a user with the same email and does not replace that user's display name. Delete removes the membership only. There is no password column. Roles are recorded and are not used to authorize API calls. A duplicate membership is 409.

Signing uses `SURGEFRONT_TOKEN_KEYS`, the same HMAC keys as the proxy. The first key signs and every key verifies. A queue admission that must sign, with no keys configured, returns 503. Bypass and reject still succeed.

## Proxy admission cap

`GET` and `PUT /api/v1/proxy/queues/{name}` read and change `max_admitted` for a YAML queue. They use `SURGEFRONT_ADMISSION_TOKEN`, not an API key. When that variable is unset the routes answer 404. The value is stored in Redis and survives a restart. See [proxy.md](proxy.md).
