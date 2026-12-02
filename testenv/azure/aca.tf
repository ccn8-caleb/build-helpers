# Container Apps: one environment with two apps running the same image.
# bh-e2e-app is the "real" app (always 1 replica); bh-e2e-app-pre is its
# pre-environment, scaled to zero until a canary deploy.

# The apps pull from the registry with this identity instead of passwords.
resource "azurerm_user_assigned_identity" "aca" {
  count               = var.enable_aca ? 1 : 0
  name                = "${var.name}-aca-pull"
  resource_group_name = azurerm_resource_group.this.name
  location            = azurerm_resource_group.this.location
  tags                = local.tags
}

resource "azurerm_role_assignment" "aca_pull" {
  count                = var.enable_aca ? 1 : 0
  scope                = azurerm_container_registry.this.id
  role_definition_name = "AcrPull"
  principal_id         = azurerm_user_assigned_identity.aca[0].principal_id
}

resource "azurerm_container_app_environment" "this" {
  count               = var.enable_aca ? 1 : 0
  name                = "${var.name}-env"
  resource_group_name = azurerm_resource_group.this.name
  location            = azurerm_resource_group.this.location
  tags                = local.tags
}

locals {
  aca_apps = { main = { suffix = "", min = 1 }, pre = { suffix = "-pre", min = 0 } }
}

resource "azurerm_container_app" "app" {
  for_each                     = var.enable_aca ? local.aca_apps : {}
  name                         = "${var.image_name}${each.value.suffix}"
  container_app_environment_id = azurerm_container_app_environment.this[0].id
  resource_group_name          = azurerm_resource_group.this.name
  revision_mode                = "Single"
  tags                         = local.tags

  identity {
    type         = "UserAssigned"
    identity_ids = [azurerm_user_assigned_identity.aca[0].id]
  }

  registry {
    server   = azurerm_container_registry.this.login_server
    identity = azurerm_user_assigned_identity.aca[0].id
  }

  # Ingress gives the revisions a health signal, and lets a request wake
  # the scaled-to-zero pre-environment, as bh's docs describe.
  ingress {
    external_enabled = true
    target_port      = 80
    traffic_weight {
      latest_revision = true
      percentage      = 100
    }
  }

  template {
    min_replicas = each.value.min
    max_replicas = 1
    container {
      name   = var.image_name
      image  = "public.ecr.aws/nginx/nginx:stable-alpine"
      cpu    = 0.25
      memory = "0.5Gi"
    }
  }

  # bh changes the image and the minimum replicas; terraform shouldn't put
  # them back.
  lifecycle {
    ignore_changes = [template]
  }

  depends_on = [azurerm_role_assignment.aca_pull]
}
