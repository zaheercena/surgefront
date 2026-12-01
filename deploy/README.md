# Deployment

Docker Compose in the repository root is the local stack. The files here are optional targets. None of them were applied or started in the environment that added them.

| Path | What it is |
| --- | --- |
| `terraform/examples/ecs-fargate` | AWS ECS Fargate, an Application Load Balancer, and Secrets Manager. See [docs/deployment/ecs.md](../docs/deployment/ecs.md). |
| `kubernetes` | Kustomize manifests. See [docs/deployment/kubernetes.md](../docs/deployment/kubernetes.md). |
| `charts/surgefront` | Helm chart for the same shape. |
| `observability` | Prometheus, Grafana, and an OpenTelemetry collector. See [docs/deployment/observability.md](../docs/deployment/observability.md). |

The container image is built from the root `Dockerfile`. This repository does not publish it. The image does not include the dashboard export.

Kubernetes is not required to run SurgeFront.
