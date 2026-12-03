# Architecture

SurgeFront is one static binary. `surgefront serve` accepts HTTP, decides what to do with each path, and shares queue state through Redis when more than one process is running. PostgreSQL is the durable control plane. The process does not terminate TLS.

The longer notes live in [docs/architecture/overview.md](docs/architecture/overview.md). This page is the map.

## Request path

```mermaid
flowchart TB
  client[Browser, worker, or SDK]
  edge[Load balancer or ingress]
  mw[Request id, traceparent, access log]

  subgraph process[surgefront serve]
    dispatch{Path}
    api["/api/v1"]
    dash["/dashboard static files"]
    proxy[YAML reverse proxy]
    room[Waiting room]
    miss[JSON not_found]
  end

  pg[(PostgreSQL)]
  redis[(Redis protocol)]
  origin[Protected origin]
  otlp[OTLP collector]

  client --> edge --> mw --> dispatch
  dispatch -->|"/api/"| api
  dispatch -->|"/dashboard when SURGEFRONT_DASHBOARD is set"| dash
  dispatch -->|any other path, proxy file set| proxy
  dispatch -->|any other path, no proxy file| miss
  dash -->|browser calls the API with the key| api
  api --> pg
  api --> redis
  proxy --> redis
  proxy -->|HTML wait| room
  proxy -->|bypass, or admitted| origin
  api -.->|optional spans| otlp
  proxy -.->|optional spans| otlp
```

`Dispatch` in `internal/api` is the branch. Middleware around it assigns `X-Request-ID`, accepts a W3C `traceparent`, writes the access log, sets security headers, and recovers panics. `/api/v1/health`, `/api/v1/ready`, `/api/v1/openapi.yaml`, and `/api/v1/metrics` do not use an API key. Metrics uses `SURGEFRONT_METRICS_TOKEN` when that variable is set.

## Two policy sources

The proxy and the admission API do not read each other's policies. They can share one Redis.

```mermaid
flowchart LR
  yaml[SURGEFRONT_PROXY_CONFIG]
  rows[PostgreSQL rows]

  yaml --> proxy[Proxy enforcer]
  rows --> admit[Admission API]

  proxy --> redis[(Redis)]
  admit --> redis

  proxy --> browser[Browser waiting room]
  admit --> worker[Worker or SDK]
```

| Door | Where the rule lives | Who it is for |
| --- | --- | --- |
| YAML proxy | The file named by `SURGEFRONT_PROXY_CONFIG` | Traffic that hits SurgeFront as a reverse proxy. Browsers that ask for HTML can enter the waiting room. Other clients receive 503 while they wait. |
| Admission API | Organizations, domains, routes, policies, and campaigns in PostgreSQL | Programs that call `POST /api/v1/queue/join` with an API key. The Go client is `sdk/go`. The JavaScript client is `sdk/js`. Neither client is required for the proxy. |

A queue policy's Redis id is the policy name in the YAML file, and the policy UUID in PostgreSQL. Queue data is rebuildable. Losing the cache makes visitors join again. Configuration is restored from PostgreSQL, not from the cache.

`SURGEFRONT_ADMISSION_TOKEN` opens `GET` and `PUT /api/v1/proxy/queues/{name}`, which change `max_admitted` for a YAML queue. The override is the Redis key `sf:max_admitted:{name}`. A restart reads it before the file is applied, so the file number does not come back. An API key does not authorize that route.

## What each store holds

```mermaid
flowchart TB
  subgraph pg[PostgreSQL]
    org[Organizations, users, memberships]
    keys[API keys, SHA-256 only]
    cfg[Upstreams, domains, routes, policies, campaigns]
    audit[Audit log and idempotency responses]
  end

  subgraph redis[Redis protocol]
    queues[Waiting and admitted sessions]
    once[Single-use token ids]
    rl[Per-key rate limits]
  end
```

Membership roles are `owner`, `administrator`, `operator`, and `viewer`. They are stored and shown. API authorization uses key scopes: `control:read`, `control:write`, `admission`, and `keys:manage`. There is no user password and no browser session. The dashboard keeps its API key in `sessionStorage`.

`surgefront migrate` applies embedded SQL before `serve`. `serve` does not migrate. An advisory lock serializes migrators. Deployment examples run migrate in an init step or an init container, then serve.

## Inside the binary

| Package | Responsibility |
| --- | --- |
| `cmd/surgefront`, `internal/cli` | `serve`, `migrate`, `org`, `apikey`, `health`, `version` |
| `internal/config` | `SURGEFRONT_*` environment |
| `internal/api` | HTTP dispatch, control API, dashboard files |
| `internal/control` | PostgreSQL records and admission decisions |
| `internal/proxy` | YAML routing, upstream dials, waiting room |
| `internal/queue` | Redis Lua scripts for join, admit, leave, and expiry |
| `internal/admission` | HMAC cookies and tokens |
| `internal/observability` | Prometheus text and optional OTLP/HTTP JSON |
| `internal/migrate` | Forward-only checksummed SQL |

Several processes are one queue. Each process has its own metrics and logs. Prometheus adds the series. `GET /api/v1/metrics` is the scrape path. `SURGEFRONT_OTLP_ENDPOINT` posts spans and does not block the request.

## Deployment shape

Local development is Docker Compose: PostgreSQL 16, Redis 7, one migration container, and the server. ECS Fargate, Kubernetes, and Helm examples in `deploy/` are optional and follow the same order: migrate, then serve, with TLS on the load balancer. The container image does not include the dashboard files. Kubernetes is not required.

The complete ECS example stores the queue in ElastiCache Serverless for Valkey. Valkey speaks this same Redis protocol. The URL is `rediss://username:password@host:6379/0`. Every queue script names its keys, and the keys for one queue share a hash tag, which is what that serverless cache accepts. `valkey_max_data_storage_gb` and `valkey_max_ecpu_per_second` are usage caps. The floor is 1 GB and 1000 processing units per second. Replacing the cache drops waiting and admitted sessions. `queue_capacity` is how many sessions the YAML policy will accept, at most 1000000. Prometheus scrapes `GET /api/v1/metrics`. Grafana queries Prometheus. `deploy/charts/observability` installs that pair and does not create the cluster.

Readiness is `GET /api/v1/ready` and pings PostgreSQL and Redis. Liveness is `GET /api/v1/health` and does not touch them. A dependency that fails after startup leaves the process up, fails readiness, and fails closed on queue decisions unless that policy is explicitly fail-open and `SURGEFRONT_ALLOW_FAIL_OPEN=true`.
