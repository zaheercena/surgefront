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
  min_lower        = 1
  min_upper        = 1
  min_numeric      = 1
  min_special      = 1
}

resource "random_password" "valkey_default" {
  length           = 32
  special          = true
  override_special = "!&#$^<>-"
  min_lower        = 1
  min_upper        = 1
  min_numeric      = 1
  min_special      = 1
}

resource "random_id" "token_key" {
  byte_length = 32
}

resource "random_password" "admission" {
  length  = 32
  special = false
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

resource "aws_elasticache_user" "default" {
  user_id       = "${var.name}-default"
  user_name     = "default"
  access_string = "off ~* &* -@all"
  engine        = "valkey"

  authentication_mode {
    type      = "password"
    passwords = [random_password.valkey_default.result]
  }
}

resource "aws_elasticache_user" "app" {
  user_id       = "${var.name}-app"
  user_name     = "${var.name}-app"
  access_string = "on ~* &* +@all"
  engine        = "valkey"

  authentication_mode {
    type      = "password"
    passwords = [random_password.redis.result]
  }
}

resource "aws_elasticache_user_group" "valkey" {
  engine        = "valkey"
  user_group_id = var.name
  user_ids      = [aws_elasticache_user.default.user_id, aws_elasticache_user.app.user_id]
}

resource "aws_elasticache_serverless_cache" "valkey" {
  engine = "valkey"
  name   = var.name

  cache_usage_limits {
    data_storage {
      minimum = 1
      maximum = var.valkey_max_data_storage_gb
      unit    = "GB"
    }
    ecpu_per_second {
      minimum = 1000
      maximum = var.valkey_max_ecpu_per_second
    }
  }

  description          = "SurgeFront queue"
  major_engine_version = "8"
  security_group_ids   = [aws_security_group.redis.id]
  subnet_ids           = aws_subnet.private[*].id
  user_group_id        = aws_elasticache_user_group.valkey.user_group_id
}

locals {
  database_url = "postgres://surgefront:${urlencode(random_password.database.result)}@${aws_db_instance.main.address}:5432/surgefront?sslmode=require"
  redis_url    = "rediss://${aws_elasticache_user.app.user_name}:${urlencode(random_password.redis.result)}@${aws_elasticache_serverless_cache.valkey.endpoint[0].address}:${aws_elasticache_serverless_cache.valkey.endpoint[0].port}/0"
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

resource "aws_secretsmanager_secret" "admission_token" {
  name                    = "${var.name}/admission-token"
  recovery_window_in_days = 0
}

resource "aws_secretsmanager_secret_version" "admission_token" {
  secret_id     = aws_secretsmanager_secret.admission_token.id
  secret_string = random_password.admission.result
}
