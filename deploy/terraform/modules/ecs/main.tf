data "aws_region" "current" {}

locals {
  secret_iam_arns = var.secret_iam_arns != null ? var.secret_iam_arns : distinct(values(var.secrets))
  environment = merge({
    SURGEFRONT_ENV        = "production"
    SURGEFRONT_HTTP_ADDR  = ":8080"
    SURGEFRONT_LOG_FORMAT = "json"
    SURGEFRONT_LOG_LEVEL  = "info"
  }, var.environment, var.efs_file_system_id == "" ? {} : { SURGEFRONT_PROXY_CONFIG = var.proxy_config_path })
  secret_list = [for key, arn in var.secrets : { name = key, valueFrom = arn }]
  log_configuration = {
    logDriver = "awslogs"
    options = {
      awslogs-group         = aws_cloudwatch_log_group.surgefront.name
      awslogs-region        = data.aws_region.current.name
      awslogs-stream-prefix = "surgefront"
    }
  }
  migrate_container = {
    name             = "migrate"
    image            = var.image
    essential        = false
    command          = ["migrate"]
    environment      = [for key, value in local.environment : { name = key, value = value }]
    secrets          = local.secret_list
    logConfiguration = local.log_configuration
  }
  serve_container = {
    name        = "surgefront"
    image       = var.image
    essential   = true
    command     = ["serve"]
    dependsOn   = [{ containerName = "migrate", condition = "SUCCESS" }]
    environment = [for key, value in local.environment : { name = key, value = value }]
    secrets     = local.secret_list
    portMappings = [{
      containerPort = 8080
      hostPort      = 8080
      protocol      = "tcp"
    }]
    mountPoints = var.efs_file_system_id == "" ? [] : [{ sourceVolume = "proxy", containerPath = "/etc/surgefront", readOnly = true }]
    healthCheck = {
      command     = ["CMD", "/surgefront", "health"]
      interval    = 30
      timeout     = 5
      retries     = 3
      startPeriod = 60
    }
    logConfiguration = local.log_configuration
  }
}

resource "terraform_data" "guards" {
  lifecycle {
    precondition {
      condition     = var.certificate_arn != "" || var.allow_insecure_listener
      error_message = "Set certificate_arn, or set allow_insecure_listener to acknowledge a plaintext listener."
    }
    precondition {
      condition     = var.efs_file_system_id == "" || var.efs_access_point_id != ""
      error_message = "efs_access_point_id is required when efs_file_system_id is set."
    }
  }
}

resource "aws_cloudwatch_log_group" "surgefront" {
  name              = "/ecs/${var.name}"
  retention_in_days = var.log_retention_days
}

resource "aws_ecs_cluster" "surgefront" {
  name = var.name
}

resource "aws_ecs_task_definition" "serve" {
  family                   = var.name
  requires_compatibilities = ["FARGATE"]
  network_mode             = "awsvpc"
  cpu                      = var.cpu
  memory                   = var.memory
  execution_role_arn       = aws_iam_role.execution.arn
  task_role_arn            = aws_iam_role.task.arn
  container_definitions    = jsonencode([local.migrate_container, local.serve_container])

  runtime_platform {
    operating_system_family = "LINUX"
    cpu_architecture        = var.cpu_architecture
  }

  dynamic "volume" {
    for_each = var.efs_file_system_id == "" ? [] : [var.efs_file_system_id]
    content {
      name = "proxy"

      efs_volume_configuration {
        file_system_id     = var.efs_file_system_id
        transit_encryption = "ENABLED"

        authorization_config {
          access_point_id = var.efs_access_point_id
          iam             = "ENABLED"
        }
      }
    }
  }
}

resource "aws_ecs_task_definition" "migrate" {
  family                   = "${var.name}-migrate"
  requires_compatibilities = ["FARGATE"]
  network_mode             = "awsvpc"
  cpu                      = var.cpu
  memory                   = var.memory
  execution_role_arn       = aws_iam_role.execution.arn
  task_role_arn            = aws_iam_role.task.arn
  container_definitions = jsonencode([{
    name             = "migrate"
    image            = var.image
    essential        = true
    command          = ["migrate"]
    environment      = [for key, value in local.environment : { name = key, value = value }]
    secrets          = local.secret_list
    logConfiguration = local.log_configuration
  }])

  runtime_platform {
    operating_system_family = "LINUX"
    cpu_architecture        = var.cpu_architecture
  }
}

resource "aws_ecs_service" "surgefront" {
  count                  = var.enable_service ? 1 : 0
  name                   = var.name
  cluster                = aws_ecs_cluster.surgefront.id
  task_definition        = aws_ecs_task_definition.serve.arn
  desired_count          = var.desired_count
  launch_type            = "FARGATE"
  enable_execute_command = false

  deployment_minimum_healthy_percent = 100
  deployment_maximum_percent         = 150
  health_check_grace_period_seconds  = 90

  deployment_circuit_breaker {
    enable   = true
    rollback = true
  }

  network_configuration {
    subnets          = var.private_subnet_ids
    security_groups  = [aws_security_group.tasks.id]
    assign_public_ip = var.assign_public_ip
  }

  load_balancer {
    target_group_arn = aws_lb_target_group.surgefront.arn
    container_name   = "surgefront"
    container_port   = 8080
  }

  depends_on = [aws_lb_listener.http_forward, aws_lb_listener.https]
}
