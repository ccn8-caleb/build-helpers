# One-time setup for running the Azure end-to-end tests from GitHub Actions:
# an app registration with a federated credential, so the e2e workflow
# signs in through OIDC and no Azure secret is stored in GitHub. Apply it
# once, by hand, with an identity that can create app registrations and
# assign roles on the subscription, then store the outputs as repository
# variables. See docs/guides/reference-environments.md#running-from-github-actions.

terraform {
  required_version = ">= 1.9"
  required_providers {
    azurerm = { source = "hashicorp/azurerm", version = "~> 5.15" }
    azuread = { source = "hashicorp/azuread", version = "~> 3.10" }
  }
}

provider "azurerm" {
  features {}
  subscription_id = var.subscription_id
}

provider "azuread" {}

variable "subscription_id" {
  description = "Subscription the tests create resources in. Null takes it from ARM_SUBSCRIPTION_ID or the az CLI."
  type        = string
  default     = null
}

variable "repository" {
  description = "GitHub repository allowed to sign in, as owner/name."
  type        = string
  default     = "ccn8-caleb/build-helpers"
}

variable "environment" {
  description = "GitHub environment the e2e jobs run in. Only jobs in it can sign in."
  type        = string
  default     = "e2e"
}

variable "openbao_engine" {
  description = <<-EOT
    Create the identity an OpenBao Azure secrets engine uses to add short-lived
    secrets to the e2e app, for local runs. By default it gets Microsoft Graph's
    Application.ReadWrite.OwnedBy and is made an owner of the e2e app and of its
    own app, so it can manage only those two (and create new, permission-less
    apps). Granting it needs someone who can give admin consent. See decision 003.
  EOT
  type        = bool
  default     = true
}

variable "openbao_graph_permission" {
  description = <<-EOT
    The Graph application permission for the OpenBao engine. OwnedBy (the default)
    limits it to apps it owns. All is a fallback in case the engine needs more
    than Microsoft's docs say: it reaches every app registration in the tenant.
  EOT
  type        = string
  default     = "Application.ReadWrite.OwnedBy"
  validation {
    condition     = contains(["Application.ReadWrite.OwnedBy", "Application.ReadWrite.All"], var.openbao_graph_permission)
    error_message = "Use Application.ReadWrite.OwnedBy or, as a fallback, Application.ReadWrite.All."
  }
}

variable "name" {
  description = "Display name of the app registration."
  type        = string
  default     = "bh-e2e-github"
}

data "azurerm_client_config" "current" {}

data "azurerm_subscription" "current" {}

resource "azuread_application" "e2e" {
  display_name = var.name
}

resource "azuread_service_principal" "e2e" {
  client_id = azuread_application.e2e.client_id
}

# Only jobs in the repository's e2e environment can sign in as the app.
resource "azuread_application_federated_identity_credential" "github" {
  application_id = azuread_application.e2e.id
  display_name   = "github-${var.environment}"
  issuer         = "https://token.actions.githubusercontent.com"
  audiences      = ["api://AzureADTokenExchange"]
  subject        = "repo:${var.repository}:environment:${var.environment}"
}

# testenv/azure creates a resource group, and AKS creates its own node
# resource group, so the identity needs Contributor on the subscription.
resource "azurerm_role_assignment" "contributor" {
  scope                = data.azurerm_subscription.current.id
  role_definition_name = "Contributor"
  principal_id         = azuread_service_principal.e2e.object_id
}

# The roles testenv/azure assigns: AcrPull for the apps and AKS nodes, and
# cluster admin on AKS for whoever runs the tests.
data "azurerm_role_definition" "assignable" {
  for_each = toset(["AcrPull", "Azure Kubernetes Service RBAC Cluster Admin"])
  name     = each.value
  scope    = data.azurerm_subscription.current.id
}

locals {
  assignable = join(", ", [for r in data.azurerm_role_definition.assignable : r.role_definition_id])
}

# Assigning roles, limited by a condition to exactly those two roles, so
# the identity can't grant itself or anyone else anything more.
resource "azurerm_role_assignment" "assign_limited" {
  scope                = data.azurerm_subscription.current.id
  role_definition_name = "Role Based Access Control Administrator"
  principal_id         = azuread_service_principal.e2e.object_id
  condition_version    = "2.0"
  condition            = <<-EOT
    (
     (
      !(ActionMatches{'Microsoft.Authorization/roleAssignments/write'})
     )
     OR
     (
      @Request[Microsoft.Authorization/roleAssignments:RoleDefinitionId] ForAnyOfAnyValues:GuidEquals {${local.assignable}}
     )
    )
    AND
    (
     (
      !(ActionMatches{'Microsoft.Authorization/roleAssignments/delete'})
     )
     OR
     (
      @Resource[Microsoft.Authorization/roleAssignments:RoleDefinitionId] ForAnyOfAnyValues:GuidEquals {${local.assignable}}
     )
    )
  EOT
}

output "E2E_AZURE_CLIENT_ID" {
  description = "Set this as the repository variable E2E_AZURE_CLIENT_ID."
  value       = azuread_application.e2e.client_id
}

output "E2E_AZURE_TENANT_ID" {
  description = "Set this as the repository variable E2E_AZURE_TENANT_ID."
  value       = data.azurerm_client_config.current.tenant_id
}

output "E2E_AZURE_SUBSCRIPTION_ID" {
  description = "Set this as the repository variable E2E_AZURE_SUBSCRIPTION_ID."
  value       = data.azurerm_subscription.current.subscription_id
}

output "E2E_AZURE_APP_OBJECT_ID" {
  description = "Object ID of the e2e app registration: the app the OpenBao engine adds short-lived secrets to (baosetup -consumer-azure-app-object-id)."
  value       = azuread_application.e2e.object_id
}

# The OpenBao Azure engine's identity. Every Microsoft Graph call the engine
# makes for a role on an existing app is allowed by
# Application.ReadWrite.OwnedBy, on apps it owns (Graph docs: get and list
# applications, addPassword, removePassword):
#   - the e2e app: read when the role is written, add and remove a secret
#     per lease;
#   - its own app: found by appId and given a new secret by rotate-root.
# So it owns exactly those two apps. Graph application permissions can't be
# scoped to particular apps; ownership is how OwnedBy is narrowed.
data "azuread_application_published_app_ids" "well_known" {
  count = var.openbao_engine ? 1 : 0
}

data "azuread_service_principal" "msgraph" {
  count     = var.openbao_engine ? 1 : 0
  client_id = data.azuread_application_published_app_ids.well_known[0].result["MicrosoftGraph"]
}

resource "azuread_application" "openbao" {
  count        = var.openbao_engine ? 1 : 0
  display_name = "${var.name}-openbao"
  required_resource_access {
    resource_app_id = data.azuread_application_published_app_ids.well_known[0].result["MicrosoftGraph"]
    resource_access {
      id   = data.azuread_service_principal.msgraph[0].app_role_ids[var.openbao_graph_permission]
      type = "Role"
    }
  }
}

resource "azuread_service_principal" "openbao" {
  count     = var.openbao_engine ? 1 : 0
  client_id = azuread_application.openbao[0].client_id
}

# Admin consent for the permission above.
resource "azuread_app_role_assignment" "openbao_graph" {
  count               = var.openbao_engine ? 1 : 0
  app_role_id         = data.azuread_service_principal.msgraph[0].app_role_ids[var.openbao_graph_permission]
  principal_object_id = azuread_service_principal.openbao[0].object_id
  resource_object_id  = data.azuread_service_principal.msgraph[0].object_id
}

# Ownership is what OwnedBy acts on. These add the engine as one more owner;
# the apps' other owners are left as they are.
resource "azuread_application_owner" "openbao_e2e" {
  count           = var.openbao_engine ? 1 : 0
  application_id  = azuread_application.e2e.id
  owner_object_id = azuread_service_principal.openbao[0].object_id
}

# Its own app, for rotate-root: Graph allows an app's own service principal
# as its owner.
resource "azuread_application_owner" "openbao_self" {
  count           = var.openbao_engine ? 1 : 0
  application_id  = azuread_application.openbao[0].id
  owner_object_id = azuread_service_principal.openbao[0].object_id
}

output "OPENBAO_AZURE_APP_ID" {
  description = "Client ID of the OpenBao engine's app: reset its credential and pipe it to baosetup -azure-root."
  value       = var.openbao_engine ? azuread_application.openbao[0].client_id : null
}

