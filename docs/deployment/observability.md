# Prometheus and Grafana examples

`deploy/observability/compose.yaml` starts Prometheus 2.55.1, Grafana 11.3.1, and an OpenTelemetry collector. It was not started. It scrapes `host.docker.internal:8080` at `/api/v1/metrics` and loads `docs/operations/grafana-dashboard.json`.

## Helm

`deploy/charts/observability` is the same pair for a Kubernetes cluster, including one on AWS. It does not create the cluster, a load balancer, or DNS. Prometheus scrapes the targets you set. Grafana queries that Prometheus. An in-cluster SurgeFront Service uses `scrape.inCluster`. A SurgeFront load balancer uses `scrape.external`. Set one of them. The chart copies `docs/operations/grafana-dashboard.json` so the install stays inside the chart.

Create the admin password outside the chart, then install. The password below is a placeholder.

```bash
kubectl create namespace observability
kubectl -n observability create secret generic observability-admin \
  --from-literal=admin-password='choose-a-password'
helm upgrade --install observability deploy/charts/observability \
  --namespace observability \
  -f deploy/charts/observability/values.example.yaml
```

`values.example.yaml` uses `shop.example.com`. Replace that host with the SurgeFront name you scrape. When `SURGEFRONT_METRICS_TOKEN` is set, create a second secret and set `scrape.bearerTokenSecret.name` to it. Prometheus sends that value as a bearer token.

Grafana is a ClusterIP service. `kubectl -n observability port-forward svc/observability-grafana 3000:3000` reaches it on this machine. Set `grafana.ingress` to publish it. On AWS, `className: alb` and the load balancer controller annotations in the example file are the inputs. The host and annotations stay yours.

Resource requests in the chart are a starting size. They are not a measured capacity. This chart was not installed by the commit that added it.

## Compose

```bash
GRAFANA_ADMIN_PASSWORD='choose-a-password' docker compose -f deploy/observability/compose.yaml up
```

Grafana will not start until `GRAFANA_ADMIN_PASSWORD` is set. Do not commit that value.

When `SURGEFRONT_METRICS_TOKEN` is set, add a Prometheus `authorization` block that reads the token from a file outside the repository. The example scrape has no token because a local process with an empty token leaves the endpoint open.

Point SurgeFront at the collector with `SURGEFRONT_OTLP_ENDPOINT=http://127.0.0.1:4318`. The collector config prints spans. It does not store them.

These containers are not part of `docker-compose.yml`. SurgeFront still needs its own PostgreSQL and Redis.
