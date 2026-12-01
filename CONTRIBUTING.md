# Contributing

SurgeFront is an Apache-2.0 project. Bug fixes, tests, and documentation are welcome. A new capability or a change to public behavior starts as an issue, and the implementation follows after a maintainer agrees it fits the product.

By submitting a contribution you license it under the [Apache License 2.0](LICENSE). Section 5 of that license is the grant. There is no separate contributor agreement.

People working in issues and pull requests follow the [Code of Conduct](CODE_OF_CONDUCT.md).

## What to work on

| Change | Start here |
| --- | --- |
| Defect in behavior that already exists | [Bug report](.github/ISSUE_TEMPLATE/bug_report.md). A pull request can come with the issue, or immediately after it, when the fix is small and tested. |
| New capability, public API, schema, or default | [Feature request](.github/ISSUE_TEMPLATE/feature_request.md). Wait for a maintainer to agree before writing the code. |
| Vulnerability | [Security advisory](https://github.com/zaheercena/surgefront/security/advisories/new). Do not open a public issue. See [SECURITY.md](SECURITY.md). |
| Docs, tests, or a typo | Open an issue, then a pull request. The pull request body still has to cite that issue id. |

Search open and closed issues before opening another one. A report needs a version (`surgefront version` or a commit), what you did, what you expected, and logs with passwords, tokens, and connection strings removed.

Questions about how to run the project belong in an issue titled as a question. A feature request describes the problem and the behavior you want, including what should stay the same.

## Branches

`main` is protected.

- Push a working branch. A direct push to `main`, a force-push, and deletion of `main` are rejected.
- Open a pull request into `main`. That is the only way a change lands.
- Put the issue id in the pull request body, written as `#123`. The `Issue link` check looks that number up in this repository. The pull request's own number does not count, and a number that is not an issue does not count.
- `Go`, `Docker Compose`, `SDKs`, and `Issue link` have to pass before the pull request can be merged.

A maintainer merges. Opening the pull request is not the merge.

## Pull requests

Use a focused branch from `main`. One pull request is one change. A bug fix does not also rewrite an unrelated package.

1. Fork the repository and create a branch.
2. Make the change. Keep the public surface accurate: do not document behavior the code does not have, and do not publish a throughput number the tests did not measure.
3. Add or update tests next to the code. `go test ./...` stays deterministic and does not need a Docker daemon.
4. Update the docs and the Unreleased section of [CHANGELOG.md](CHANGELOG.md) when a user can observe the change.
5. Open the pull request with the summary, the issue id, and the test plan from the template.

A maintainer reviews the pull request. CI runs formatting, `go vet`, staticcheck, race tests, `govulncheck`, the Docker Compose job, and the SDK tests. A green run that skipped a failing test is not accepted. Review comments are part of the change. The maintainer merges.

Commit subjects are imperative and say why the change exists. `Fix readiness when Redis ping fails` is a subject. The body can explain the constraint the one-line subject cannot.

## Checks to run

Install Go 1.27.4 or newer. Setup, package layout, and configuration are in [docs/development/README.md](docs/development/README.md).

```bash
gofmt -w .
go vet ./...
go test ./...
```

`make check` runs formatting, vet, and tests. CI also runs:

```bash
test -z "$(gofmt -l .)"
go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...
go test -race -count=1 ./...
go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...
```

`go test ./...` from the repository root does not enter `sdk/go`, which is its own module. When you change a client, also run:

```bash
cd sdk/go && go test ./... && go vet ./...
cd sdk/js && npm test
```

Node 20 or newer is enough for `sdk/js`. A dashboard change needs `npm run build` in `web/` and a check of the screen a user sees.

## Rules that keep the project reviewable

These are the same constraints the code already follows.

- Go stays idiomatic. Prefer the standard library. A new dependency needs a reason in the pull request.
- The process is one binary. Do not split it into services, and do not make Kubernetes, a service mesh, or Kafka required to run it.
- The YAML proxy does not read PostgreSQL policies. The admission API does not reconfigure that file.
- API keys and scopes authorize the API. Membership roles are stored and are not permissions.
- Queue decisions fail closed. `on_error: open` is available only when the operator sets `SURGEFRONT_ALLOW_FAIL_OPEN=true`.
- Do not log secrets. Redact connection URLs and tokens.
- Do not commit credentials, `.env` files, or generated secrets. `.env.example` is the sample.
- Do not edit a migration after it has been applied. Add `migrations/NNNN_name.up.sql`. The runner stores a SHA-256 checksum. SQL runs inside a transaction, so do not use `BEGIN`, `COMMIT`, `VACUUM`, or `CONCURRENTLY`.
- Session ids are bearer capabilities. Metrics, audit listings, queue snapshots, and dashboard pages do not display them.

A pull request that only reformats unrelated code, or that replaces a working design because another tool is popular, will be closed with a pointer at this list.
