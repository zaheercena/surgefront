locals {
  validation_record = one(aws_acm_certificate.site.domain_validation_options)
}

output "acm_validation_name" {
  description = "DNS CNAME name for the ACM certificate. Add this before the second apply."
  value       = local.validation_record.resource_record_name
}

output "acm_validation_value" {
  description = "DNS CNAME target for the ACM certificate."
  value       = local.validation_record.resource_record_value
}

output "load_balancer_dns_name" {
  description = "DNS CNAME target for domain_name. Empty until enable_service is true."
  value       = var.enable_service ? module.surgefront[0].load_balancer_dns_name : ""
}

output "next_step" {
  description = "The DNS record this apply is waiting on."
  value       = var.enable_service ? "Point ${var.domain_name} at ${module.surgefront[0].load_balancer_dns_name}. Leave any CDN cache off for that name." : "Add a CNAME from ${local.validation_record.resource_record_name} to ${local.validation_record.resource_record_value}. Then run terraform apply -var enable_service=true."
}
