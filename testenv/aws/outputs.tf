# These are bh's pipeline variables: the e2e runner sets them from
# `terraform output -json`, the way a pipeline sets CI/CD variables.

output "DOCKER_REGISTRY_URI" {
  description = "The ECR registry (account and region host)."
  value       = split("/", aws_ecr_repository.app.repository_url)[0]
}

output "DEST_IMAGE" {
  description = "The repository bh pushes to and deploys."
  value       = aws_ecr_repository.app.name
}

output "ecs_cluster" {
  description = "ECS cluster (CONTAINER_CLUSTER for the ECS target), or null when disabled."
  value       = var.enable_ecs ? aws_ecs_cluster.this[0].name : null
}

output "ecs_service" {
  description = "The ECS service that runs 1 task (CONTAINER_SERVICE for stable deploys)."
  value       = var.enable_ecs ? aws_ecs_service.app["main"].name : null
}

output "ecs_pre_service" {
  description = "The ECS pre-environment service, idle at 0 tasks (CONTAINER_SERVICE for canary deploys)."
  value       = var.enable_ecs ? aws_ecs_service.app["pre"].name : null
}

output "eks_cluster" {
  description = "EKS cluster (CONTAINER_CLUSTER for the k8s target), or null when disabled."
  value       = var.enable_eks ? aws_eks_cluster.this[0].name : null
}

output "region" {
  description = "AWS region."
  value       = var.region
}

output "ecs_task_family" {
  description = "Task definition family bh registers revisions of; make testenv-aws-down deletes them all after destroying."
  value       = var.enable_ecs ? var.image_name : null
}
