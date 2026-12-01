# SurgeFront

Traffic orchestration infrastructure.

SurgeFront is an open-source, self-hosted platform for controlling how requests enter applications. The product goal is a reverse proxy that can pass traffic through, hold it in a virtual waiting room, or reject it, without requiring changes to application code.

This repository has the process foundation, a Redis-backed queue engine, a reverse proxy that enforces bypass, reject, and queue policies from a YAML file, a public waiting room for queued browsers, a PostgreSQL-backed control and admission API, and a management dashboard for that API. The YAML proxy does not read those database records. Clients that do not ask for HTML still receive a 503 while they wait. Request rates, wait times, and proxy latency are Prometheus metrics on `GET /api/v1/metrics`. The dashboard lists those names and does not graph them.

**Website:** [surgefront.braneiq.com](https://surgefront.braneiq.com)  
**Module:** `github.com/zaheercena/surgefront`  
**License:** Apache License 2.0

## Status

| Capability | Status |
| --- | --- |
| Configuration, structured logging, graceful shutdown | Implemented |
| PostgreSQL and Redis connectivity | Implemented |
| Forward-only SQL migrations | Implemented |
| `GET /api/v1/health` and `GET /api/v1/ready` | Implemented |
| Distributed queue engine | Implemented in `internal/queue`. FIFO and priority queues, atomic admission, session expiry. |
| Reverse proxy | Implemented. Domain and path routing, upstream allowlisting, queue enforcement, signed admission cookies, WebSocket and streaming. Configured by YAML. It does not read PostgreSQL policies. |
| Control and admission API | Implemented under `/api/v1`. API keys, scopes, upstreams, domains, routes, policies, campaigns, audit, queue join/status/leave, and admission validate. OpenAPI at `GET /api/v1/openapi.yaml`. |
| Public waiting room | Implemented on the proxy. Browsers are redirected to a branded page with position, estimated wait, server-sent events, and a polling fallback. |
| Dashboard | Implemented. A static Next.js UI is served at `/dashboard` when `SURGEFRONT_DASHBOARD` points at its export directory. It uses an API key in `sessionStorage`. |
| Metrics and tracing | Implemented. `GET /api/v1/metrics` is Prometheus text. Trace ids follow W3C `traceparent`, and `SURGEFRONT_OTLP_ENDPOINT` exports OTLP/HTTP JSON. The dashboard does not graph those series. |
| Load tests | k6 scripts are in `tests/load`. This repository does not publish a throughput number from them. |
| Deployment examples | Terraform for ECS Fargate, Kubernetes manifests, and a Helm chart. They were not applied. |
| Client SDKs | Go module `sdk/go` and JavaScript module `sdk/js`. The proxy does not require them. |

## Verify the foundation

```bash
go test ./...
go vet ./...
```

The Go tests start PostgreSQL 16 through `embedded-postgres` and Redis through an in-process server. The first run downloads PostgreSQL binaries and needs network access. Binaries are cached under `$TMPDIR/surgefront-embedded-postgres`.

## Commands

```bash
go build -o bin/surgefront ./cmd/surgefront

surgefront version
surgefront migrate
surgefront org create --name NAME --slug SLUG
surgefront apikey create --org SLUG --name NAME --scopes SCOPE[,SCOPE]
surgefront serve
surgefront health
surgefront health --ready
```

`serve` listens only after PostgreSQL and Redis both accept connections. It does not apply migrations. Run `migrate` first, then `org create` and `apikey create`. The key secret is printed once on stdout. A later dependency failure keeps the process alive and fails readiness; liveness stays successful.

Set `SURGEFRONT_PROXY_CONFIG` to a YAML file to proxy traffic. Leave it unset and the listener still serves the control API, health, and readiness. Paths under `/api/` are never proxied. Set `SURGEFRONT_DASHBOARD` to the absolute path of `web/out` to serve the management UI at `/dashboard`. Queue policies fail closed when Redis errors. A policy can fail open only when it says `on_error: open`, and production also requires `SURGEFRONT_ALLOW_FAIL_OPEN=true`. See [the proxy](docs/architecture/proxy.md), [the API](docs/architecture/api.md), and [the dashboard](docs/architecture/dashboard.md).

## Endpoints

| Method and path | Meaning |
| --- | --- |
| `GET /api/v1/health` | Liveness. Returns the process version and does not touch PostgreSQL or Redis. Unauthenticated. |
| `GET /api/v1/ready` | Readiness. Returns 200 only when both dependencies respond. The body lists checks and does not include error text. Unauthenticated. |
| `GET /api/v1/openapi.yaml` | OpenAPI 3 document for the control and admission API. Unauthenticated. |

Other `/api/v1` routes require `Authorization: Bearer`. They are listed in [docs/architecture/api.md](docs/architecture/api.md). Paths under `/api/` always go to this API. `/dashboard` is the management UI when `SURGEFRONT_DASHBOARD` is set. With a proxy file, every other path is handled by the proxy. Without a proxy file, those paths return a JSON `not_found` error. Wrong methods return `method_not_allowed`.

## Docker Compose

`docker-compose.yml` is the intended local stack: PostgreSQL 16, Redis 7, a one-shot migration, and the server. It was not executed in the environment that produced this phase because Docker was not installed. Do not treat `docker compose up` as verified until it has been run. See [docs/deployment/docker-compose.md](docs/deployment/docker-compose.md).

Development credentials in that file are rejected when `SURGEFRONT_ENV=production`.

## Documentation

- [Architecture diagram](ARCHITECTURE.md)
- [Development](docs/development/README.md)
- [Architecture](docs/architecture/overview.md)
- [Queue engine](docs/architecture/queue.md)
- [Reverse proxy](docs/architecture/proxy.md)
- [Control and admission API](docs/architecture/api.md)
- [Dashboard](docs/architecture/dashboard.md)
- [Observability](docs/operations/observability.md)
- [Backup and recovery](docs/operations/backup.md)
- [Upgrades](docs/operations/upgrade.md)
- [Docker Compose](docs/deployment/docker-compose.md)
- [ECS Fargate](docs/deployment/ecs.md)
- [Kubernetes and Helm](docs/deployment/kubernetes.md)
- [Prometheus and Grafana examples](docs/deployment/observability.md)
- [Protect one route](docs/integration/one-route.md)
- [Security](SECURITY.md)
- [Contributing](CONTRIBUTING.md)
