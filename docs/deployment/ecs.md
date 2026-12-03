# ECS Fargate

`deploy/terraform/examples/ecs-fargate` is an AWS example: an Application Load Balancer, an ECS cluster, and a Fargate service. It was not applied. `terraform plan` needs an existing VPC, two public subnets, two private subnets, a container image you push, and Secrets Manager secrets. This module does not create RDS, ElastiCache, CloudFront, or WAF.

The intended path is the internet, then CloudFront or AWS WAF if you add them, then this load balancer, then SurgeFront, then the protected application. RDS PostgreSQL and a Redis-protocol cache are the dependencies. Pass their URLs as secrets. Production still requires `sslmode=require`, `verify-ca`, or `verify-full` on PostgreSQL, and `rediss://` with a password on the cache. ElastiCache Serverless for Valkey also needs the username in that URL: `rediss://user:password@host:6379/0`.

## What the module creates

- A Fargate service. Each task runs `surgefront migrate`, waits for exit 0, then runs `surgefront serve`. The migration lock wait is 60 seconds, so a rollout stays at one extra task.
- A separate migrate task definition for a one-off run. The service task already migrates.
- An internet-facing load balancer. `GET /api/v1/ready` must return 200. The container check calls `surgefront health`, which is liveness and does not fail the task on a Redis outage.
- Security groups that allow the load balancer to reach port 8080, and the tasks to reach DNS, 443, 5432, and 6379.
- CloudWatch logs in `/ecs/<name>`.
- An execution role that can read the listed secrets. The task role is empty unless you mount EFS for a proxy file.

A public listener requires `certificate_arn`. `allow_insecure_listener = true` is the explicit switch for plaintext HTTP. The default refuses to plan without one of those.

`secrets` must include `SURGEFRONT_DATABASE_URL`, `SURGEFRONT_REDIS_URL`, and `SURGEFRONT_TOKEN_KEYS`. Add `SURGEFRONT_METRICS_TOKEN` for the metrics endpoint and `SURGEFRONT_ADMISSION_TOKEN` to change `max_admitted` while the service is running. The module sets `SURGEFRONT_ENV=production`. Do not put URLs or token keys in `environment`.

The published image does not exist in this repository. Build `Dockerfile` and push it yourself. The image does not contain the dashboard export, so `SURGEFRONT_DASHBOARD` stays unset. A proxy file is a path. Mount it from EFS with `efs_file_system_id` and `efs_access_point_id`, or leave both empty and serve only the control API.

Private subnets need NAT or VPC endpoints for ECR, Secrets Manager, and CloudWatch. `assign_public_ip` stays false.

## Apply

```bash
cd deploy/terraform/examples/ecs-fargate
terraform init
terraform plan \
  -var region=us-east-1 \
  -var vpc_id=vpc-0123456789abcdef0 \
  -var 'public_subnet_ids=["subnet-aaa","subnet-bbb"]' \
  -var 'private_subnet_ids=["subnet-ccc","subnet-ddd"]' \
  -var image=123456789012.dkr.ecr.us-east-1.amazonaws.com/surgefront:dev \
  -var certificate_arn=arn:aws:acm:us-east-1:123456789012:certificate/example \
  -var 'secrets={SURGEFRONT_DATABASE_URL="arn:aws:secretsmanager:us-east-1:123456789012:secret:database",SURGEFRONT_REDIS_URL="arn:aws:secretsmanager:us-east-1:123456789012:secret:redis",SURGEFRONT_TOKEN_KEYS="arn:aws:secretsmanager:us-east-1:123456789012:secret:token-keys"}'
```

Those ARNs are placeholders. An apply creates a load balancer and a log group, which are billed. This repository's checks did not call AWS.

## Complete example

`deploy/terraform/examples/ecs-fargate-complete` creates the VPC, NAT gateway, RDS PostgreSQL, ElastiCache Serverless for Valkey, secrets, ECR image, EFS proxy file, ACM certificate, and this module. It does not create DNS records. Set `region`, `domain_name`, and `origin_url` in `terraform.tfvars`. `queue_capacity` is the YAML waiting-line limit, from 1 to 1000000. `valkey_max_data_storage_gb` and `valkey_max_ecpu_per_second` are usage caps, not reserved nodes. The cache still bills its floor of 1 GB and 1000 processing units per second. Replacing the cache deletes the queue. Visitors join again. The first apply prints the certificate validation record. After that record exists, a second apply with `enable_service=true` prints the load balancer DNS name. See the example README for the commands.

After the service is healthy:

```bash
curl -fsS "http://$(terraform output -raw load_balancer_dns_name)/api/v1/ready"
```

Use HTTPS when a certificate is set. Readiness can be green before any queue policy exists. It only pings PostgreSQL and Redis.
