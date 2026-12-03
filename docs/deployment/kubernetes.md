# Kubernetes and Helm

Kubernetes is optional. Docker Compose remains the local deployment. These manifests were not applied.

The raw manifests are `deploy/kubernetes`. The chart is `deploy/charts/surgefront`. Both run `surgefront migrate` in an init container, then `serve`. Pods use uid 65532, a read-only root filesystem, and no service-account token. Readiness is `GET /api/v1/ready`. Liveness is `GET /api/v1/health`.

The image name `surgefront:local` is a placeholder. This repository does not publish an image, and the image does not include the dashboard files.

## Secret

Create the namespace, then a secret. The values below are the shape, not a usable password.

```bash
kubectl apply -f deploy/kubernetes/namespace.yaml
kubectl -n surgefront create secret generic surgefront-env \
  --from-literal=SURGEFRONT_DATABASE_URL='postgres://USER:PASSWORD@postgres.internal:5432/surgefront?sslmode=require' \
  --from-literal=SURGEFRONT_REDIS_URL='rediss://:PASSWORD@redis.internal:6379/0' \
  --from-literal=SURGEFRONT_TOKEN_KEYS='kid:BASE64' \
  --from-literal=SURGEFRONT_METRICS_TOKEN='16-or-more-characters'
```

Then:

```bash
kubectl apply -k deploy/kubernetes
```

The secret is not part of the kustomization, so a later apply does not overwrite it. This deployment does not mount a proxy file. Until you add one, paths outside `/api/` are `not_found`.

## Helm

```bash
helm template surgefront deploy/charts/surgefront --set existingSecret=surgefront-env
helm upgrade --install surgefront deploy/charts/surgefront --set existingSecret=surgefront-env
```

`existingSecret` is required. The chart fails the template when it is empty. Set `proxy.enabled` and `proxy.config` to mount a YAML file at `/etc/surgefront/proxy.yaml`. That file is the proxy. It does not read PostgreSQL policies.

`serviceMonitor.enabled` emits a Prometheus Operator `ServiceMonitor`. Leave it false unless that CRD is installed. When the metrics token is set, also set `serviceMonitor.bearerTokenSecret`. An open metrics endpoint is what you get when the token is empty.

`deploy/charts/observability` installs Prometheus and Grafana in the cluster and scrapes either this Service or an external SurgeFront host. Use that chart or a ServiceMonitor, so the same endpoint is not scraped twice. See [the observability example](observability.md).

Resource requests in the chart are a starting size. They are not a measured capacity.
