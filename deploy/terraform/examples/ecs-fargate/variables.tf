variable "region" {
  type = string
}

variable "name" {
  type    = string
  default = "surgefront"
}

variable "vpc_id" {
  type = string
}

variable "public_subnet_ids" {
  type = list(string)
}

variable "private_subnet_ids" {
  type = list(string)
}

variable "image" {
  description = "Image you built and pushed. This repository does not publish one."
  type        = string
}

variable "certificate_arn" {
  type    = string
  default = ""
}

variable "allow_insecure_listener" {
  type    = bool
  default = false
}

variable "secrets" {
  description = "Secret ARNs for the database URL, Redis URL, and token keys."
  type        = map(string)
}

variable "enable_service" {
  type    = bool
  default = true
}
