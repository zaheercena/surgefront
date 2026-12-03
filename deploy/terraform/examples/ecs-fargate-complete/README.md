# Complete ECS example

This example creates a VPC, a NAT gateway, RDS PostgreSQL 16, ElastiCache Serverless for Valkey, Secrets Manager values, an ECR image built from this repository, an EFS proxy file, an ACM certificate, and the ECS service in `deploy/terraform/modules/ecs`. It does not create DNS records.

Copy `terraform.tfvars.example` to `terraform.tfvars` and set `region`, `domain_name`, and `origin_url`. `domain_name` is the browser host. `origin_url` is where admitted traffic is forwarded. Those two hosts must be different, or SurgeFront dials itself after DNS points `domain_name` at the load balancer.

The generated proxy file queues `domain_name`. `queue_capacity` is how many people can wait, at most 1000000. The token bucket starts full, so the first visitors are admitted. Once 20 sessions are admitted, later browsers are sent to `/__surgefront/wait`. Edit `proxy.yaml.tftpl` to change the admission rate. `origin_health_path` must return a 2xx status from the origin.

The AWS CLI and Docker must both be available on the machine that runs apply. NAT, the load balancer, RDS, and Valkey start billing on the first apply. Valkey Serverless bills for stored data and processing units, with a floor of 1 GB and 1000 units per second. `valkey_max_data_storage_gb` (1–5000, default 5) and `valkey_max_ecpu_per_second` (1000–15000000, default 5000) are caps. `queue_capacity` defaults to 10000 and cannot exceed 1000000.

The cache has two users. `default` is turned off. The application user is `<name>-app`, and `SURGEFRONT_REDIS_URL` is `rediss://<name>-app:<password>@<endpoint>:6379/0`. Replacing the cache deletes waiting and admitted sessions. PostgreSQL configuration stays.

## First apply

```bash
cd deploy/terraform/examples/ecs-fargate-complete
cp terraform.tfvars.example terraform.tfvars
terraform init
terraform apply
```

Read `acm_validation_name` and `acm_validation_value`. Add that CNAME at your DNS provider and leave it. Leave `domain_name` where it is.

## Second apply

Wait until ACM issues the certificate, or let this apply wait for it.

```bash
terraform apply -var enable_service=true
```

Read `load_balancer_dns_name`. Point `domain_name` at that name. Leave any CDN cache off for that record. The load balancer is the peer SurgeFront sees, so the proxy trusts the VPC CIDR and accepts `X-Forwarded-Proto` from it.

Before changing that record, replace `shop.example.com` and `ALB_IP`:

```bash
curl -fsS --resolve shop.example.com:443:ALB_IP https://shop.example.com/api/v1/ready
curl -sI --resolve shop.example.com:443:ALB_IP -H 'Accept: text/html' https://shop.example.com/
```

Readiness only proves PostgreSQL and the cache. The page request is the origin page or `303` to `/__surgefront/wait`.

`SURGEFRONT_ADMISSION_TOKEN` is created with the service. `GET` and `PUT /api/v1/proxy/queues/<policy name>` change `max_admitted` while tasks are running. The value is stored in the cache and kept across a restart.

After the second apply, leave `enable_service=true` on every later apply. A later apply that omits it uses the default `false` and deletes the service.

`terraform destroy` removes the example. Pass `-var enable_service=true` when the service exists so Terraform destroys it from the current configuration.
