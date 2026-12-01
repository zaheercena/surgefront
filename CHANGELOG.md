# Changelog

## Unreleased

### Added

- Phase 1 foundation: configuration, structured logging, HTTP server lifecycle, graceful shutdown, PostgreSQL and Redis connectivity, checksummed forward-only migrations, and health and readiness endpoints.
- Redis-backed queue engine with FIFO and priority ordering, atomic admission, session expiry, and idle cleanup. It is not exposed as a public HTTP API.
- Reverse proxy from a versioned YAML file: domain and path routing, upstream dial checks, queue enforcement, HMAC admission cookies, WebSocket upgrades, and streaming routes.
- Control and admission API under `/api/v1`: API keys and scopes, upstreams, domains, routes, policies, campaigns, audit logs, queue join/status/leave, and admission validation. PostgreSQL is the source of truth for those records. The YAML proxy does not read them.
- Public waiting room served by the proxy for queued browsers: branded page, queue position, server-sent updates, polling fallback, and a redirect back to the original path after admission.
- Management dashboard at `/dashboard`, served from `SURGEFRONT_DASHBOARD`. It signs in with an API key and reads the control API. `GET /api/v1/principal`, `GET /api/v1/queues`, and `/api/v1/members` support that UI.
- Prometheus metrics at `GET /api/v1/metrics`, W3C trace propagation, and optional OTLP/HTTP export. Access logs redact queue-status session ids. k6 scripts live in `tests/load` and have no published throughput result.
- ECS Fargate Terraform, Kubernetes manifests, a Helm chart, and a Prometheus, Grafana, and collector example. None of those were applied. Go and JavaScript clients for the admission API live in `sdk/go` and `sdk/js`.
