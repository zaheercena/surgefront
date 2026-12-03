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
| Deployment examples | Terraform for ECS Fargate, including a complete stack with Valkey Serverless. Kubernetes manifests and Helm charts are optional. |
| Client SDKs | Go module `sdk/go` and JavaScript module `sdk/js`. The proxy does not require them. |
| Live admission cap | `GET` and `PUT /api/v1/proxy/queues/{name}` change `max_admitted` while the process is running. The value is stored in the cache. |
| Observability chart | `deploy/charts/observability` installs Prometheus and Grafana. Prometheus scrapes SurgeFront. Grafana queries Prometheus. |

## Clone

```bash
git clone https://github.com/zaheercena/surgefront.git
cd surgefront
```

Every command below that does not name another directory runs from this checkout.

## Deploy on AWS

The complete example is `deploy/terraform/examples/ecs-fargate-complete`. Apply it from that directory. It creates a VPC, a NAT gateway, RDS PostgreSQL 16, ElastiCache Serverless for Valkey, Secrets Manager values, an ECR image built from this checkout, an EFS proxy file, an ACM certificate, and the ECS service in `deploy/terraform/modules/ecs`. DNS records stay yours. The thinner example `deploy/terraform/examples/ecs-fargate` expects you to bring the VPC, image, certificate, and secrets.

Terraform generates the database password, the Valkey user password, the token keys, and `SURGEFRONT_ADMISSION_TOKEN`. Leave those in Secrets Manager. `terraform.tfvars` is gitignored. Put only your region, public host, and origin there.

You need the AWS CLI, Terraform, and Docker on the machine that runs apply. The CLI must already be able to call the account. NAT, the load balancer, RDS, and Valkey start billing on the first apply. Valkey bills for stored data and processing units, with a floor of 1 GB and 1000 units per second.

### 1. Configure

```bash
cd deploy/terraform/examples/ecs-fargate-complete
cp terraform.tfvars.example terraform.tfvars
```

Edit `terraform.tfvars`:

| Name | Meaning |
| --- | --- |
| `region` | AWS region for the whole example. |
| `domain_name` | The host browsers use. |
| `origin_url` | Where admitted traffic is forwarded. Use a different host from `domain_name`. |
| `enable_service` | Leave `false` for the first apply. |
| `queue_capacity` | Waiting sessions the YAML policy accepts, from 1 to 1000000. Default 10000. |
| `valkey_max_data_storage_gb` | Valkey data cap in GB, from 1 to 5000. Default 5. |
| `valkey_max_ecpu_per_second` | Valkey processing-unit cap, from 1000 to 15000000. Default 5000. |

`origin_url` must answer `origin_health_path` with a 2xx status. The default path is `/`. The generated policy is named `line`: 20 visitors may be inside at once, and 5 are admitted each second. Edit `proxy.yaml.tftpl` to change that rate. `queue_capacity` is the length of the line, up to one million sessions.

### 2. First apply

Still in `deploy/terraform/examples/ecs-fargate-complete`:

```bash
terraform init
terraform apply
```

Read `acm_validation_name` and `acm_validation_value`. At your DNS provider, add that CNAME and leave it. Leave `domain_name` where it is until the certificate is issued.

### 3. Second apply

```bash
terraform apply -var enable_service=true
```

Write `enable_service = true` into `terraform.tfvars` after this succeeds. A later apply that falls back to the default `false` deletes the service.

Read `load_balancer_dns_name`. Point `domain_name` at that name with a CNAME. Leave any CDN cache off for that record so the load balancer sees the client. The proxy trusts the VPC CIDR and accepts `X-Forwarded-Proto` from it.

Valkey has two users. `default` is turned off. The application user is `<name>-app`. The task receives `rediss://<name>-app:<password>@<endpoint>:6379/0` from Secrets Manager. Replacing the cache deletes waiting and admitted sessions. PostgreSQL configuration stays.

### 4. See that traffic goes through SurgeFront

Replace the host with your `domain_name`. Run these from any machine that can reach the site:

```bash
curl -fsS https://shop.example.com/api/v1/ready
curl -sI -H 'Accept: text/html' https://shop.example.com/
```

Readiness returns 200 when PostgreSQL and Valkey both answer. A queued browser is `303` to `/__surgefront/wait`. Responses that passed through SurgeFront set `sf_session`. An admitted response also sets `sf_admit`. The origin URL itself still bypasses the queue.

### 5. Change how many visitors are inside

The cap is `max_admitted` on policy `line`. Read `SURGEFRONT_ADMISSION_TOKEN` from Secrets Manager on your machine. The example stores it under the secret name `<name>/admission-token`.

```bash
curl -fsS -H "Authorization: Bearer $SURGEFRONT_ADMISSION_TOKEN" \
  https://shop.example.com/api/v1/proxy/queues/line

curl -fsS -X PUT -H "Authorization: Bearer $SURGEFRONT_ADMISSION_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"max_admitted":20}' \
  https://shop.example.com/api/v1/proxy/queues/line
```

The value must be from 1 to 1000000. It is written to the cache, so a restart keeps it. Lowering it does not revoke someone who is already admitted. A missing token is 401. When the variable is unset, the route is 404.

### 6. Prometheus and Grafana

Metrics are `GET /api/v1/metrics` on the SurgeFront host. Prometheus scrapes that path. Grafana reads Prometheus. The chart does not create a cluster, a load balancer, or DNS.

From the repository root, after you have a cluster and `kubectl` aimed at it:

```bash
kubectl create namespace observability
kubectl -n observability create secret generic observability-admin \
  --from-literal=admin-password="$GRAFANA_ADMIN_PASSWORD"
helm upgrade --install observability deploy/charts/observability \
  --namespace observability \
  -f deploy/charts/observability/values.example.yaml
kubectl -n observability port-forward svc/observability-grafana 3000:3000
```

Set `GRAFANA_ADMIN_PASSWORD` in your shell first. Copy `deploy/charts/observability/values.example.yaml` and replace `shop.example.com` with your `domain_name`. The dashboard panels are waiting sessions, admitted sessions, admission rate, request results, and proxy latency. Details are in [docs/deployment/observability.md](docs/deployment/observability.md).

### Remove the stack

From `deploy/terraform/examples/ecs-fargate-complete`, with the service still in state:

```bash
terraform destroy -var enable_service=true
```

Delete the Kubernetes cluster you created for Grafana separately. The Helm release lives only in that cluster.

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
| `GET /api/v1/metrics` | Prometheus text for this process. Sends a bearer token when `SURGEFRONT_METRICS_TOKEN` is set. |
| `GET` or `PUT /api/v1/proxy/queues/{name}` | Read or change `max_admitted` for a YAML queue. Uses `SURGEFRONT_ADMISSION_TOKEN`. |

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
