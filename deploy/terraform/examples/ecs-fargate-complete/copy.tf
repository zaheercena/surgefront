resource "aws_security_group" "copy" {
  name        = "${var.name}-copy"
  description = "One-shot task that writes the proxy file to EFS"
  vpc_id      = aws_vpc.main.id
}

resource "aws_vpc_security_group_egress_rule" "copy_https" {
  security_group_id = aws_security_group.copy.id
  description       = "AWS APIs and the AWS CLI package"
  ip_protocol       = "tcp"
  from_port         = 443
  to_port           = 443
  cidr_ipv4         = "0.0.0.0/0"
}

resource "aws_vpc_security_group_egress_rule" "copy_dns_udp" {
  security_group_id = aws_security_group.copy.id
  description       = "DNS"
  ip_protocol       = "udp"
  from_port         = 53
  to_port           = 53
  cidr_ipv4         = "0.0.0.0/0"
}

resource "aws_vpc_security_group_egress_rule" "copy_dns_tcp" {
  security_group_id = aws_security_group.copy.id
  description       = "DNS"
  ip_protocol       = "tcp"
  from_port         = 53
  to_port           = 53
  cidr_ipv4         = "0.0.0.0/0"
}

resource "aws_vpc_security_group_egress_rule" "copy_efs" {
  security_group_id            = aws_security_group.copy.id
  description                  = "EFS"
  ip_protocol                  = "tcp"
  from_port                    = 2049
  to_port                      = 2049
  referenced_security_group_id = aws_security_group.efs.id
}

resource "aws_vpc_security_group_ingress_rule" "efs_copy" {
  security_group_id            = aws_security_group.efs.id
  description                  = "Proxy file copy"
  ip_protocol                  = "tcp"
  from_port                    = 2049
  to_port                      = 2049
  referenced_security_group_id = aws_security_group.copy.id
}

resource "aws_cloudwatch_log_group" "copy" {
  name              = "/ecs/${var.name}-copy"
  retention_in_days = 7
}

resource "aws_ecs_cluster" "copy" {
  name = "${var.name}-copy"
}

resource "aws_iam_role" "copy_execution" {
  name               = "${var.name}-copy-execution"
  assume_role_policy = data.aws_iam_policy_document.ecs_assume.json
}

resource "aws_iam_role_policy_attachment" "copy_execution" {
  role       = aws_iam_role.copy_execution.name
  policy_arn = "arn:aws:iam::aws:policy/service-role/AmazonECSTaskExecutionRolePolicy"
}

resource "aws_iam_role" "copy_task" {
  name               = "${var.name}-copy-task"
  assume_role_policy = data.aws_iam_policy_document.ecs_assume.json
}

data "aws_iam_policy_document" "ecs_assume" {
  statement {
    actions = ["sts:AssumeRole"]
    principals {
      type        = "Service"
      identifiers = ["ecs-tasks.amazonaws.com"]
    }
  }
}

data "aws_iam_policy_document" "copy_task" {
  statement {
    actions   = ["s3:GetObject"]
    resources = ["${aws_s3_bucket.proxy.arn}/proxy.yaml"]
  }

  statement {
    actions = [
      "elasticfilesystem:ClientMount",
      "elasticfilesystem:ClientWrite",
    ]
    resources = [aws_efs_file_system.proxy.arn]

    condition {
      test     = "StringEquals"
      variable = "elasticfilesystem:AccessPointArn"
      values   = [aws_efs_access_point.proxy.arn]
    }
  }
}

resource "aws_iam_role_policy" "copy_task" {
  name   = "${var.name}-copy-task"
  role   = aws_iam_role.copy_task.id
  policy = data.aws_iam_policy_document.copy_task.json
}

resource "aws_ecs_task_definition" "copy" {
  family                   = "${var.name}-copy"
  requires_compatibilities = ["FARGATE"]
  network_mode             = "awsvpc"
  cpu                      = 512
  memory                   = 1024
  execution_role_arn       = aws_iam_role.copy_execution.arn
  task_role_arn            = aws_iam_role.copy_task.arn

  runtime_platform {
    operating_system_family = "LINUX"
    cpu_architecture        = "X86_64"
  }

  container_definitions = jsonencode([{
    name       = "copy"
    image      = "public.ecr.aws/amazonlinux/amazonlinux:2023"
    essential  = true
    entryPoint = ["/bin/bash", "-c"]
    command = [
      "dnf install -y awscli && aws s3 cp s3://${aws_s3_bucket.proxy.bucket}/proxy.yaml /mnt/proxy/proxy.yaml && test -s /mnt/proxy/proxy.yaml",
    ]
    environment = [
      { name = "AWS_REGION", value = data.aws_region.current.name },
      { name = "AWS_DEFAULT_REGION", value = data.aws_region.current.name },
    ]
    mountPoints = [{
      sourceVolume  = "proxy"
      containerPath = "/mnt/proxy"
      readOnly      = false
    }]
    logConfiguration = {
      logDriver = "awslogs"
      options = {
        awslogs-group         = aws_cloudwatch_log_group.copy.name
        awslogs-region        = data.aws_region.current.name
        awslogs-stream-prefix = "copy"
      }
    }
  }])

  volume {
    name = "proxy"

    efs_volume_configuration {
      file_system_id     = aws_efs_file_system.proxy.id
      transit_encryption = "ENABLED"

      authorization_config {
        access_point_id = aws_efs_access_point.proxy.id
        iam             = "ENABLED"
      }
    }
  }
}

resource "terraform_data" "proxy_copy" {
  triggers_replace = aws_s3_object.proxy.etag

  depends_on = [
    aws_ecs_task_definition.copy,
    aws_iam_role_policy.copy_task,
    aws_iam_role_policy_attachment.copy_execution,
    aws_efs_mount_target.proxy,
    aws_efs_file_system_policy.proxy,
    aws_nat_gateway.main,
    aws_route_table_association.private,
    aws_vpc_security_group_ingress_rule.efs_copy,
  ]

  provisioner "local-exec" {
    interpreter = ["/bin/bash", "-c"]
    command     = file("${path.module}/copy-proxy.sh")
    environment = {
      CLUSTER  = aws_ecs_cluster.copy.name
      TASK_DEF = aws_ecs_task_definition.copy.arn
      SUBNET   = aws_subnet.private[0].id
      SG       = aws_security_group.copy.id
    }
  }
}
