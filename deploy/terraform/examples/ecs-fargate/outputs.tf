output "load_balancer_dns_name" {
  value = module.surgefront.load_balancer_dns_name
}

output "cluster_name" {
  value = module.surgefront.cluster_name
}

output "migrate_task_definition_arn" {
  value = module.surgefront.migrate_task_definition_arn
}
