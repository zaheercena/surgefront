resource "random_password" "database" {
  length  = 32
  special = true
  # Shared with Redis. ElastiCache only allows this set, and RDS rejects / @ " and space.
  override_special = "!&#$^<>-"
}

resource "random_password" "redis" {
  length           = 32
  special          = true
  override_special = "!&#$^<>-"
}

resource "random_id" "token_key" {
  byte_length = 32
}

resource "aws_security_group" "postgres" {
  name        = "${var.name}-postgres"
  description = "PostgreSQL for SurgeFront"
  vpc_id      = aws_vpc.main.id
}

resource "aws_security_group" "redis" {
  name        = "${var.name}-redis"
  description = "Redis for SurgeFront"
  vpc_id      = aws_vpc.main.id
}

resource "aws_db_subnet_group" "main" {
  name       = var.name
  subnet_ids = aws_subnet.private[*].id
}

resource "aws_db_parameter_group" "main" {
  name   = "${var.name}-postgres16"
  family = "postgres16"

  parameter {
    name         = "rds.force_ssl"
    value        = "1"
    apply_method = "pending-reboot"
  }
}

resource "aws_db_instance" "main" {
  identifier                 = var.name
  engine                     = "postgres"
  engine_version             = "16"
  instance_class             = var.db_instance_class
  allocated_storage          = 20
  storage_encrypted          = true
  db_name                    = "surgefront"
  username                   = "surgefront"
  password                   = random_password.database.result
  db_subnet_group_name       = aws_db_subnet_group.main.name
  parameter_group_name       = aws_db_parameter_group.main.name
  vpc_security_group_ids     = [aws_security_group.postgres.id]
  publicly_accessible        = false
  multi_az                   = false
  backup_retention_period    = 1
  deletion_protection        = false
  skip_final_snapshot        = true
  auto_minor_version_upgrade = true
  apply_immediately          = true
}

resource "aws_elasticache_subnet_group" "main" {
  name       = var.name
  subnet_ids = aws_subnet.private[*].id
}

resource "aws_elasticache_replication_group" "redis" {
  replication_group_id       = var.name
  description                = "SurgeFront queue"
  engine                     = "redis"
  engine_version             = "7.1"
  node_type                  = var.redis_node_type
  num_cache_clusters         = 1
  automatic_failover_enabled = false
  port                       = 6379
  subnet_group_name          = aws_elasticache_subnet_group.main.name
  security_group_ids         = [aws_security_group.redis.id]
  at_rest_encryption_enabled = true
  transit_encryption_enabled = true
  auth_token                 = random_password.redis.result
  apply_immediately          = true
  auto_minor_version_upgrade = true
}

locals {
  database_url = "postgres://surgefront:${urlencode(random_password.database.result)}@${aws_db_instance.main.address}:5432/surgefront?sslmode=require"
  redis_url    = "rediss://:${urlencode(random_password.redis.result)}@${aws_elasticache_replication_group.redis.primary_endpoint_address}:6379/0"
  token_keys   = "v1:${random_id.token_key.b64_std}"
}

resource "aws_secretsmanager_secret" "database_url" {
  name                    = "${var.name}/database-url"
  recovery_window_in_days = 0
}

resource "aws_secretsmanager_secret_version" "database_url" {
  secret_id     = aws_secretsmanager_secret.database_url.id
  secret_string = local.database_url
}

resource "aws_secretsmanager_secret" "redis_url" {
  name                    = "${var.name}/redis-url"
  recovery_window_in_days = 0
}

resource "aws_secretsmanager_secret_version" "redis_url" {
  secret_id     = aws_secretsmanager_secret.redis_url.id
  secret_string = local.redis_url
}

resource "aws_secretsmanager_secret" "token_keys" {
  name                    = "${var.name}/token-keys"
  recovery_window_in_days = 0
}

resource "aws_secretsmanager_secret_version" "token_keys" {
  secret_id     = aws_secretsmanager_secret.token_keys.id
  secret_string = local.token_keys
}
