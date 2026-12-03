locals {
  proxy_yaml = templatefile("${path.module}/proxy.yaml.tftpl", {
    vpc_cidr           = var.vpc_cidr
    origin_url         = var.origin_url
    origin_health_path = var.origin_health_path
    domain_name        = var.domain_name
    queue_capacity     = var.queue_capacity
  })
}

resource "aws_s3_bucket" "proxy" {
  bucket_prefix = "${var.name}-proxy-"
  force_destroy = true
}

resource "aws_s3_bucket_public_access_block" "proxy" {
  bucket = aws_s3_bucket.proxy.id

  block_public_acls       = true
  block_public_policy     = true
  ignore_public_acls      = true
  restrict_public_buckets = true
}

resource "aws_s3_bucket_server_side_encryption_configuration" "proxy" {
  bucket = aws_s3_bucket.proxy.id

  rule {
    apply_server_side_encryption_by_default {
      sse_algorithm = "AES256"
    }
  }
}

resource "aws_s3_object" "proxy" {
  bucket       = aws_s3_bucket.proxy.id
  key          = "proxy.yaml"
  content      = local.proxy_yaml
  content_type = "application/yaml"
  etag         = md5(local.proxy_yaml)

  depends_on = [aws_s3_bucket_public_access_block.proxy]
}

resource "aws_efs_file_system" "proxy" {
  encrypted = true
}

resource "aws_efs_file_system_policy" "proxy" {
  file_system_id = aws_efs_file_system.proxy.id
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Sid       = "MountThroughTarget"
      Effect    = "Allow"
      Principal = { AWS = "*" }
      Action = [
        "elasticfilesystem:ClientMount",
        "elasticfilesystem:ClientWrite",
        "elasticfilesystem:ClientRootAccess",
      ]
      Condition = {
        Bool = {
          "elasticfilesystem:AccessedViaMountTarget" = "true"
          "aws:SecureTransport"                      = "true"
        }
      }
    }]
  })
}

resource "aws_efs_access_point" "proxy" {
  file_system_id = aws_efs_file_system.proxy.id

  posix_user {
    uid = 65532
    gid = 65532
  }

  root_directory {
    path = "/proxy"
    creation_info {
      owner_uid   = 65532
      owner_gid   = 65532
      permissions = "0755"
    }
  }
}

resource "aws_security_group" "efs" {
  name        = "${var.name}-efs"
  description = "EFS mount targets for the SurgeFront proxy file"
  vpc_id      = aws_vpc.main.id
}

resource "aws_efs_mount_target" "proxy" {
  count = 2

  file_system_id  = aws_efs_file_system.proxy.id
  subnet_id       = aws_subnet.private[count.index].id
  security_groups = [aws_security_group.efs.id]
}
