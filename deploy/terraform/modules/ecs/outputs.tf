output "cluster_name" {
  value = aws_ecs_cluster.surgefront.name
}

output "service_name" {
  value = try(aws_ecs_service.surgefront[0].name, "")
}

output "load_balancer_dns_name" {
  value = aws_lb.surgefront.dns_name
}

output "task_security_group_id" {
  description = "Security group attached to Fargate tasks. Allow this group into PostgreSQL, Redis, and EFS."
  value       = aws_security_group.tasks.id
}

output "migrate_task_definition_arn" {
  description = "One-off task. The service task also runs migrate before serve."
  value       = aws_ecs_task_definition.migrate.arn
}

output "log_group_name" {
  value = aws_cloudwatch_log_group.surgefront.name
}
