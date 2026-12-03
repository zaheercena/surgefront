variable "region" {
  description = "AWS region for every resource in this example, including the ACM certificate."
  type        = string
}

variable "name" {
  description = "Name prefix. The ECS module uses the same value for the load balancer."
  type        = string
  default     = "surgefront"

  validation {
    condition     = can(regex("^[a-z][a-z0-9-]{0,30}$", var.name))
    error_message = "name must be a short lowercase DNS label."
  }
}

variable "domain_name" {
  description = "Browser host SurgeFront matches. Point this name at the load balancer after the second apply."
  type        = string

  validation {
    condition     = can(regex("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$", var.domain_name))
    error_message = "domain_name must be a DNS hostname."
  }
}

variable "origin_url" {
  description = "Absolute https URL of the protected origin. Its host must stay on the origin after domain_name points at this load balancer."
  type        = string

  validation {
    condition     = can(regex("^https://[^/:]+", var.origin_url)) && regex("^https://([^/:]+)", var.origin_url)[0] != var.domain_name
    error_message = "origin_url must be an absolute https URL whose host is not domain_name."
  }
}

variable "origin_health_path" {
  description = "Path probed on the origin. A response outside 2xx marks the upstream down."
  type        = string
  default     = "/"
}

variable "vpc_cidr" {
  description = "CIDR for the VPC. The proxy trusts this range because the load balancer is inside it."
  type        = string
  default     = "10.0.0.0/16"
}

variable "db_instance_class" {
  type    = string
  default = "db.t4g.micro"
}

variable "valkey_max_data_storage_gb" {
  description = "Maximum data Valkey Serverless will store. This is a cap, not reserved capacity. A million waiting sessions needs room above the 1 GB minimum."
  type        = number
  default     = 5

  validation {
    condition     = var.valkey_max_data_storage_gb >= 1 && var.valkey_max_data_storage_gb <= 5000
    error_message = "valkey_max_data_storage_gb must be from 1 to 5000."
  }
}

variable "valkey_max_ecpu_per_second" {
  description = "Maximum ElastiCache processing units per second for Valkey Serverless. This is a cap, not reserved capacity."
  type        = number
  default     = 5000

  validation {
    condition     = var.valkey_max_ecpu_per_second >= 1000 && var.valkey_max_ecpu_per_second <= 15000000
    error_message = "valkey_max_ecpu_per_second must be from 1000 to 15000000."
  }
}

variable "queue_capacity" {
  description = "Maximum waiting sessions for the example queue. The engine accepts at most 1000000."
  type        = number
  default     = 10000

  validation {
    condition     = var.queue_capacity >= 1 && var.queue_capacity <= 1000000
    error_message = "queue_capacity must be from 1 to 1000000."
  }
}

variable "image_tag" {
  type    = string
  default = "dev"
}

variable "enable_service" {
  description = "Create the load balancer and ECS service. Leave false until the ACM validation record exists in DNS, then leave it true."
  type        = bool
  default     = false
}
