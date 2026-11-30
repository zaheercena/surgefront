# Changelog

## Unreleased

### Added

- Phase 1 foundation: configuration, structured logging, HTTP server lifecycle, graceful shutdown, PostgreSQL and Redis connectivity, checksummed forward-only migrations, and health and readiness endpoints.
- Redis-backed queue engine with FIFO and priority ordering, atomic admission, session expiry, and idle cleanup. It is not exposed as a public HTTP API.
- Reverse proxy from a versioned YAML file: domain and path routing, upstream dial checks, queue enforcement, HMAC admission cookies, WebSocket upgrades, and streaming routes.
