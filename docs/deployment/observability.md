# Prometheus and Grafana examples

`deploy/observability/compose.yaml` starts Prometheus 2.55.1, Grafana 11.3.1, and an OpenTelemetry collector. It was not started. It scrapes `host.docker.internal:8080` at `/api/v1/metrics` and loads `docs/operations/grafana-dashboard.json`.

```bash
GRAFANA_ADMIN_PASSWORD='choose-a-password' docker compose -f deploy/observability/compose.yaml up
```

Grafana will not start until `GRAFANA_ADMIN_PASSWORD` is set. Do not commit that value.

When `SURGEFRONT_METRICS_TOKEN` is set, add a Prometheus `authorization` block that reads the token from a file outside the repository. The example scrape has no token because a local process with an empty token leaves the endpoint open.

Point SurgeFront at the collector with `SURGEFRONT_OTLP_ENDPOINT=http://127.0.0.1:4318`. The collector config prints spans. It does not store them.

These containers are not part of `docker-compose.yml`. SurgeFront still needs its own PostgreSQL and Redis.
