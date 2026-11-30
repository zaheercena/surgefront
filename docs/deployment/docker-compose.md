# Docker Compose

This stack is the local shape of a SurgeFront deployment: PostgreSQL, Redis, a one-shot migration, and the server. It was not started in the environment that added these files, because Docker was not installed there. Run it before relying on it.

```bash
docker compose up -d --build
curl -fsS http://127.0.0.1:8080/api/v1/health
curl -fsS http://127.0.0.1:8080/api/v1/ready
docker compose logs server
docker compose down
```

`docker compose down -v` also deletes the PostgreSQL and Redis volumes.

Copying `.env.example` to `.env` is optional. Compose uses the same values as defaults. If you create `.env`, keep the hostnames `postgres` and `redis`. A URL that points at `127.0.0.1` is the container itself, not the database service.

Published ports bind to `127.0.0.1` only:

| Host | Container | Service |
| --- | --- | --- |
| `127.0.0.1:8080` | `8080` | surgefront |
| `127.0.0.1:5432` | `5432` | PostgreSQL |
| `127.0.0.1:6379` | `6379` | Redis |

The server image is distroless and runs as a non-root user. Its health check calls `surgefront health`, which is liveness. A Redis outage therefore does not by itself fail the container health check. Use `/api/v1/ready` on a load balancer.

`migrate` runs to completion before `server` starts. Running it again is safe when the checksums match. The Compose environment is `development`, which is what permits the plaintext ports and the password `surgefront`. A production deployment must set `SURGEFRONT_ENV=production` and supply TLS endpoints and non-default passwords. See `SECURITY.md`.

PostgreSQL data is stored in the `postgres-data` volume. Redis append-only mode is enabled for the local volume. Queue data, once it exists, is still ephemeral product state: losing Redis must be recoverable by visitors joining again. Do not treat Redis as the source of configuration.

The image build args `VERSION`, `COMMIT`, and `BUILD_DATE` are written into `surgefront version`. They default to `dev`, `none`, and `unknown`.
