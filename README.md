# SurgeFront

Traffic orchestration infrastructure.

SurgeFront is an open-source, self-hosted platform for controlling how requests enter applications. The product goal is a reverse proxy that can pass traffic through, hold it in a virtual waiting room, or reject it, without requiring changes to application code.

This repository has the process foundation, a Redis-backed queue engine, and a reverse proxy that enforces bypass, reject, and queue policies from a YAML file. It does not yet expose a waiting-room HTTP API or a dashboard. A queued visitor receives a 503 holding response, not a branded waiting room.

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
| Distributed queue engine | Implemented in `internal/queue`. FIFO and priority queues, atomic admission, session expiry. No public queue HTTP API. |
| Reverse proxy | Implemented. Domain and path routing, upstream allowlisting, queue enforcement, signed admission cookies, WebSocket and streaming. Configured by YAML, not by an API. |
| Waiting-room HTTP API | Not started. The proxy issues and checks admission tokens itself. |
| Control API, campaigns, and policies | Not started |
| Dashboard and waiting-room page | Not started |
| Metrics, tracing, and load tests | Not started |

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
surgefront serve
surgefront health
surgefront health --ready
```

`serve` listens only after PostgreSQL and Redis both accept connections. It does not apply migrations. Run `migrate` first. A later dependency failure keeps the process alive and fails readiness; liveness stays successful.

Set `SURGEFRONT_PROXY_CONFIG` to a YAML file to proxy traffic. Leave it unset and the listener still serves only health and readiness. Queue policies fail closed when Redis errors. A policy can fail open only when it says `on_error: open`, and production also requires `SURGEFRONT_ALLOW_FAIL_OPEN=true`. See [the proxy](docs/architecture/proxy.md).

## Endpoints

| Method and path | Meaning |
| --- | --- |
| `GET /api/v1/health` | Liveness. Returns the process version and does not touch PostgreSQL or Redis. |
| `GET /api/v1/ready` | Readiness. Returns 200 only when both dependencies respond. The body lists checks and does not include error text. |

Without a proxy file, unknown paths return a JSON `not_found` error and wrong methods return `method_not_allowed`. With a proxy file, `/api/v1/health` and `/api/v1/ready` still win on any host. Every other path is handled by the proxy.

## Docker Compose

`docker-compose.yml` is the intended local stack: PostgreSQL 16, Redis 7, a one-shot migration, and the server. It was not executed in the environment that produced this phase because Docker was not installed. Do not treat `docker compose up` as verified until it has been run. See [docs/deployment/docker-compose.md](docs/deployment/docker-compose.md).

Development credentials in that file are rejected when `SURGEFRONT_ENV=production`.

## Documentation

- [Development](docs/development/README.md)
- [Architecture](docs/architecture/overview.md)
- [Queue engine](docs/architecture/queue.md)
- [Reverse proxy](docs/architecture/proxy.md)
- [Docker Compose](docs/deployment/docker-compose.md)
- [Security](SECURITY.md)
- [Contributing](CONTRIBUTING.md)
