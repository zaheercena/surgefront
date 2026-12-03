variable "name" {
  description = "Name prefix for SurgeFront resources."
  type        = string
  default     = "surgefront"

  validation {
    condition     = can(regex("^[a-z][a-z0-9-]{0,30}$", var.name))
    error_message = "name must be a short lowercase DNS label."
  }
}

variable "vpc_id" {
  description = "VPC for the load balancer and tasks."
  type        = string
}

variable "public_subnet_ids" {
  description = "Subnets for the load balancer."
  type        = list(string)

  validation {
    condition     = length(var.public_subnet_ids) >= 2
    error_message = "Provide at least two subnets for the load balancer."
  }
}

variable "private_subnet_ids" {
  description = "Subnets for Fargate tasks. These need a path to ECR, Secrets Manager, CloudWatch, RDS, and ElastiCache."
  type        = list(string)

  validation {
    condition     = length(var.private_subnet_ids) >= 2
    error_message = "Provide at least two subnets for the tasks."
  }
}

variable "image" {
  description = "SurgeFront image. This repository does not publish one."
  type        = string
}

variable "cpu_architecture" {
  description = "Fargate CPU architecture."
  type        = string
  default     = "X86_64"

  validation {
    condition     = contains(["X86_64", "ARM64"], var.cpu_architecture)
    error_message = "cpu_architecture must be X86_64 or ARM64."
  }
}

variable "cpu" {
  description = "Fargate CPU units. This is a starting size, not a measured capacity."
  type        = number
  default     = 512
}

variable "memory" {
  description = "Fargate memory in MiB. This is a starting size, not a measured capacity."
  type        = number
  default     = 1024
}

variable "desired_count" {
  description = "Number of tasks. More than one shares queue state through Redis."
  type        = number
  default     = 2

  validation {
    condition     = var.desired_count >= 1 && var.desired_count <= 20
    error_message = "desired_count must be from 1 to 20."
  }
}

variable "enable_service" {
  description = "Create the ECS service. Each task runs migrate before serve."
  type        = bool
  default     = true
}

variable "certificate_arn" {
  description = "ACM certificate for the HTTPS listener. Leave empty only with allow_insecure_listener."
  type        = string
  default     = ""
}

variable "allow_insecure_listener" {
  description = "Forward plaintext HTTP on port 80. Leave this false and set certificate_arn for a public listener."
  type        = bool
  default     = false
}

variable "ingress_cidrs" {
  description = "CIDRs allowed to reach the load balancer."
  type        = list(string)
  default     = ["0.0.0.0/0"]
}

variable "secrets" {
  description = "Environment name to Secrets Manager valueFrom. Plaintext secrets use the secret ARN. Include SURGEFRONT_DATABASE_URL, SURGEFRONT_REDIS_URL, and SURGEFRONT_TOKEN_KEYS."
  type        = map(string)

  validation {
    condition = alltrue([
      for key in ["SURGEFRONT_DATABASE_URL", "SURGEFRONT_REDIS_URL", "SURGEFRONT_TOKEN_KEYS"] : contains(keys(var.secrets), key)
    ])
    error_message = "secrets must include SURGEFRONT_DATABASE_URL, SURGEFRONT_REDIS_URL, and SURGEFRONT_TOKEN_KEYS."
  }
}

variable "secret_iam_arns" {
  description = "Secret ARNs for iam:GetSecretValue. Set this when valueFrom uses a JSON key suffix that is not itself an IAM resource."
  type        = list(string)
  default     = null
}

variable "environment" {
  description = "Extra plain environment variables. URLs and token keys belong in secrets."
  type        = map(string)
  default     = {}

  validation {
    condition = alltrue([
      for key in keys(var.environment) : !contains([
        "SURGEFRONT_ENV",
        "SURGEFRONT_DATABASE_URL",
        "SURGEFRONT_REDIS_URL",
        "SURGEFRONT_TOKEN_KEYS",
        "SURGEFRONT_METRICS_TOKEN",
        "SURGEFRONT_ADMISSION_TOKEN",
      ], key)
    ])
    error_message = "Set SURGEFRONT_ENV in the module. Put URLs, token keys, and the metrics token in secrets."
  }
}

variable "efs_file_system_id" {
  description = "Optional EFS file system that holds the proxy YAML. Empty leaves the process as the control API only."
  type        = string
  default     = ""
}

variable "efs_access_point_id" {
  description = "EFS access point used when efs_file_system_id is set."
  type        = string
  default     = ""
}

variable "proxy_config_path" {
  description = "Path of the proxy YAML inside the task. Used only with EFS."
  type        = string
  default     = "/etc/surgefront/proxy.yaml"
}

variable "log_retention_days" {
  description = "CloudWatch log retention."
  type        = number
  default     = 30
}

variable "extra_egress_ports" {
  description = "Additional egress ports from the tasks, such as an OTLP collector."
  type        = list(number)
  default     = []
}

variable "assign_public_ip" {
  description = "Give tasks a public IP. Leave false when the private subnets use NAT or VPC endpoints."
  type        = bool
  default     = false
}
