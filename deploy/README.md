# Deployment

Docker Compose in the repository root is the local stack. The AWS path is `terraform/examples/ecs-fargate-complete`. Run its Terraform commands from that directory. The other files are optional.

| Path | What it is |
| --- | --- |
| `terraform/examples/ecs-fargate` | AWS ECS Fargate, an Application Load Balancer, and Secrets Manager. You supply the VPC, image, certificate, and secrets. See [docs/deployment/ecs.md](../docs/deployment/ecs.md). |
| `terraform/examples/ecs-fargate-complete` | The same service, plus a VPC, NAT gateway, RDS, Valkey Serverless, secrets, the image build, a proxy file, and an ACM certificate. DNS stays manual. |
| `kubernetes` | Kustomize manifests. See [docs/deployment/kubernetes.md](../docs/deployment/kubernetes.md). |
| `charts/surgefront` | Helm chart for the same shape. |
| `charts/observability` | Helm chart for Prometheus and Grafana. Scrape targets come from values. See [docs/deployment/observability.md](../docs/deployment/observability.md). |
| `observability` | Local Prometheus, Grafana, and an OpenTelemetry collector. |

The container image is built from the root `Dockerfile`. This repository does not publish it. The image does not include the dashboard export.

Kubernetes is not required to run SurgeFront.
