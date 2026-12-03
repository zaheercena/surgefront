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

variable "redis_node_type" {
  type    = string
  default = "cache.t4g.micro"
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
