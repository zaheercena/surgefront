resource "aws_acm_certificate" "site" {
  domain_name       = var.domain_name
  validation_method = "DNS"

  lifecycle {
    create_before_destroy = true
  }
}

resource "aws_acm_certificate_validation" "site" {
  count = var.enable_service ? 1 : 0

  certificate_arn         = aws_acm_certificate.site.arn
  validation_record_fqdns = [for record in aws_acm_certificate.site.domain_validation_options : record.resource_record_name]
}

module "surgefront" {
  count  = var.enable_service ? 1 : 0
  source = "../../modules/ecs"

  name                = var.name
  vpc_id              = aws_vpc.main.id
  public_subnet_ids   = aws_subnet.public[*].id
  private_subnet_ids  = aws_subnet.private[*].id
  image               = local.image
  certificate_arn     = aws_acm_certificate_validation.site[0].certificate_arn
  desired_count       = 1
  extra_egress_ports  = [2049]
  efs_file_system_id  = aws_efs_file_system.proxy.id
  efs_access_point_id = aws_efs_access_point.proxy.id
  secrets = {
    SURGEFRONT_DATABASE_URL    = aws_secretsmanager_secret.database_url.arn
    SURGEFRONT_REDIS_URL       = aws_secretsmanager_secret.redis_url.arn
    SURGEFRONT_TOKEN_KEYS      = aws_secretsmanager_secret.token_keys.arn
    SURGEFRONT_ADMISSION_TOKEN = aws_secretsmanager_secret.admission_token.arn
  }
  environment = {
    SURGEFRONT_PROXY_GENERATION = aws_s3_object.proxy.etag
  }

  depends_on = [
    terraform_data.image,
    terraform_data.proxy_copy,
    aws_secretsmanager_secret_version.database_url,
    aws_secretsmanager_secret_version.redis_url,
    aws_secretsmanager_secret_version.token_keys,
    aws_secretsmanager_secret_version.admission_token,
  ]
}

resource "aws_vpc_security_group_ingress_rule" "postgres_tasks" {
  count = var.enable_service ? 1 : 0

  security_group_id            = aws_security_group.postgres.id
  description                  = "SurgeFront tasks"
  ip_protocol                  = "tcp"
  from_port                    = 5432
  to_port                      = 5432
  referenced_security_group_id = module.surgefront[0].task_security_group_id
}

resource "aws_vpc_security_group_ingress_rule" "redis_tasks" {
  count = var.enable_service ? 1 : 0

  security_group_id            = aws_security_group.redis.id
  description                  = "SurgeFront tasks"
  ip_protocol                  = "tcp"
  from_port                    = 6379
  to_port                      = 6379
  referenced_security_group_id = module.surgefront[0].task_security_group_id
}

resource "aws_vpc_security_group_ingress_rule" "efs_tasks" {
  count = var.enable_service ? 1 : 0

  security_group_id            = aws_security_group.efs.id
  description                  = "SurgeFront tasks"
  ip_protocol                  = "tcp"
  from_port                    = 2049
  to_port                      = 2049
  referenced_security_group_id = module.surgefront[0].task_security_group_id
}
