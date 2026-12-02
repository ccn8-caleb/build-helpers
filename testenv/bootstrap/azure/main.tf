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
