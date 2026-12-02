# AKS: a free-tier cluster with one node. With aks_entra_auth (the
# default), local accounts are off and sign-in goes through Microsoft
# Entra ID with Azure RBAC, so `az aks get-credentials` writes a kubeconfig
# that uses kubelogin, which bh converts to the Azure CLI's sign-in.
#
# The Kubernetes objects aren't created here: the e2e runner applies
# testenv/k8s/app.yaml, the same manifest it uses on EKS.

resource "azurerm_kubernetes_cluster" "this" {
  count                  = var.enable_aks ? 1 : 0
  name                   = "${var.name}-aks"
  resource_group_name    = azurerm_resource_group.this.name
  location               = azurerm_resource_group.this.location
  dns_prefix             = var.name
  sku_tier               = "Free"
  local_account_disabled = var.aks_entra_auth
  tags                   = local.tags

  default_node_pool {
    name       = "system"
    node_count = 1
    vm_size    = var.aks_node_vm_size
  }

  identity {
    type = "SystemAssigned"
  }

  # Classic node pools (the one above), not node auto-provisioning.
  node_provisioning_profile {
    mode = "Manual"
  }

  dynamic "azure_active_directory_role_based_access_control" {
    for_each = var.aks_entra_auth ? [1] : []
    content {
      azure_rbac_enabled = true
      tenant_id          = data.azurerm_client_config.current.tenant_id
    }
  }
}

# Whoever runs terraform (you, or the CI identity) runs the tests, so they
# get cluster admin through Azure RBAC.
resource "azurerm_role_assignment" "aks_admin" {
  count                = var.enable_aks && var.aks_entra_auth ? 1 : 0
  scope                = azurerm_kubernetes_cluster.this[0].id
  role_definition_name = "Azure Kubernetes Service RBAC Cluster Admin"
  principal_id         = data.azurerm_client_config.current.object_id
}

# The nodes pull test images from the registry.
resource "azurerm_role_assignment" "aks_pull" {
  count                            = var.enable_aks ? 1 : 0
  scope                            = azurerm_container_registry.this.id
  role_definition_name             = "AcrPull"
  principal_id                     = azurerm_kubernetes_cluster.this[0].kubelet_identity[0].object_id
  skip_service_principal_aad_check = true
}
