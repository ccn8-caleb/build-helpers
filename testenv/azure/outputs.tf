# These are bh's pipeline variables: the e2e runner sets them from
# `terraform output -json`, the way a pipeline sets CI/CD variables.

output "DOCKER_REGISTRY_URI" {
  description = "The Azure Container Registry's login server."
  value       = azurerm_container_registry.this.login_server
}

output "DEST_IMAGE" {
  description = "The repository bh pushes to and deploys."
  value       = var.image_name
}

output "CONTAINER_GROUP" {
  description = "The resource group of the container apps and the AKS cluster."
  value       = azurerm_resource_group.this.name
}

output "aca_app" {
  description = "The container app that runs 1 replica (CONTAINER_SERVICE for stable deploys), or null when disabled."
  value       = var.enable_aca ? azurerm_container_app.app["main"].name : null
}

output "aca_pre_app" {
  description = "The pre-environment container app, scaled to zero (CONTAINER_SERVICE for canary deploys)."
  value       = var.enable_aca ? azurerm_container_app.app["pre"].name : null
}

output "aks_cluster" {
  description = "AKS cluster (CONTAINER_CLUSTER for the k8s target), or null when disabled."
  value       = var.enable_aks ? azurerm_kubernetes_cluster.this[0].name : null
}
