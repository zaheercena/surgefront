# SurgeFront

Traffic orchestration infrastructure.

SurgeFront is an open-source, self-hosted platform for controlling how requests enter applications. The product goal is a reverse proxy that can pass traffic through, hold it in a virtual waiting room, or reject it, without requiring changes to application code.

This repository has the process foundation and a Redis-backed queue engine. It does not yet proxy traffic, expose a waiting-room HTTP API, or provide a dashboard.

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
| Distributed queue engine | Implemented in `internal/queue`. FIFO and priority queues, atomic admission, session expiry. No HTTP API and no signed tokens. |
| Reverse proxy | Not started |
| Waiting-room HTTP API and admission tokens | Not started |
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

`serve` listens only after PostgreSQL and Redis both accept connections. It does not apply migrations. Run `migrate` first. A later dependency failure keeps the process alive and fails readiness; liveness stays successful. There is no fail-open mode.

## Endpoints

| Method and path | Meaning |
| --- | --- |
| `GET /api/v1/health` | Liveness. Returns the process version and does not touch PostgreSQL or Redis. |
| `GET /api/v1/ready` | Readiness. Returns 200 only when both dependencies respond. The body lists checks and does not include error text. |

Unknown paths return a JSON `not_found` error. Wrong methods return `method_not_allowed`.

## Docker Compose

`docker-compose.yml` is the intended local stack: PostgreSQL 16, Redis 7, a one-shot migration, and the server. It was not executed in the environment that produced this phase because Docker was not installed. Do not treat `docker compose up` as verified until it has been run. See [docs/deployment/docker-compose.md](docs/deployment/docker-compose.md).

Development credentials in that file are rejected when `SURGEFRONT_ENV=production`.

## Documentation

- [Development](docs/development/README.md)
- [Architecture](docs/architecture/overview.md)
- [Queue engine](docs/architecture/queue.md)
- [Docker Compose](docs/deployment/docker-compose.md)
- [Security](SECURITY.md)
- [Contributing](CONTRIBUTING.md)
