# Changelog

## Unreleased

### Added

- Phase 1 foundation: configuration, structured logging, HTTP server lifecycle, graceful shutdown, PostgreSQL and Redis connectivity, checksummed forward-only migrations, and health and readiness endpoints.
- Redis-backed queue engine with FIFO and priority ordering, atomic admission, session expiry, and idle cleanup. It is not exposed over HTTP.
