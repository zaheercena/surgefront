# Contributing

SurgeFront is early. Phase 1 is the process foundation. Do not add proxy, queue, or dashboard behavior in a change that claims to be a small fix unless that work is explicitly in scope.

## Setup

Install Go 1.27.4 or newer. Tests download a temporary PostgreSQL 16 on first run.

```bash
gofmt -w .
go test ./...
go vet ./...
```

`make check` runs those three.

## Changes

- Keep the default `go test ./...` deterministic. Do not require a running Docker daemon for it.
- Do not edit a migration file after it has been applied anywhere. Add a new `migrations/NNNN_name.up.sql` file. The runner stores a SHA-256 checksum and refuses mismatches.
- Migration SQL runs inside a transaction. Do not use `BEGIN`, `COMMIT`, or `CONCURRENTLY`.
- Do not log secrets. Connection URLs must go through `config.RedactURL` or `logging.Redact`.
- Do not put credentials in the repository. `.env` is ignored. `.env.example` is the documented development sample.
- Update the README status table when a capability moves from not started to implemented.

## Review

Explain the behavior change and how it was tested. A green test run that skips a failing test is not acceptable.
