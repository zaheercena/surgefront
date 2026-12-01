# Changelog

## Unreleased

### Added

- Phase 1 foundation: configuration, structured logging, HTTP server lifecycle, graceful shutdown, PostgreSQL and Redis connectivity, checksummed forward-only migrations, and health and readiness endpoints.
- Redis-backed queue engine with FIFO and priority ordering, atomic admission, session expiry, and idle cleanup. It is not exposed as a public HTTP API.
- Reverse proxy from a versioned YAML file: domain and path routing, upstream dial checks, queue enforcement, HMAC admission cookies, WebSocket upgrades, and streaming routes.
- Control and admission API under `/api/v1`: API keys and scopes, upstreams, domains, routes, policies, campaigns, audit logs, queue join/status/leave, and admission validation. PostgreSQL is the source of truth for those records. The YAML proxy does not read them. `GET /api/v1/metrics` is not implemented.
- Public waiting room served by the proxy for queued browsers: branded page, queue position, server-sent updates, polling fallback, and a redirect back to the original path after admission.
