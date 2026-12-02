# Reference environment on Azure for bh's end-to-end tests: an Azure
# Container Registry, a Container Apps environment with an app and its
# pre-environment, and an AKS cluster with Microsoft Entra ID sign-in.
# Built to be created, tested against and destroyed in one go.
# See docs/guides/reference-environments.md.

terraform {
  required_version = ">= 1.9"
  required_providers {
    azurerm = { source = "hashicorp/azurerm", version = "~> 5.15" }
    random  = { source = "hashicorp/random", version = "~> 3.9" }
  }
}

provider "azurerm" {
  features {}
  subscription_id = var.subscription_id # null: from ARM_SUBSCRIPTION_ID or the az CLI
}

data "azurerm_client_config" "current" {}

locals {
  tags = { "bh-e2e" = var.name, "managed-by" = "terraform", "env" = var.env_tag, "owner" = var.owner_tag }
}

resource "azurerm_resource_group" "this" {
  name     = "${var.name}-rg"
  location = var.location
  tags     = local.tags
}

# Registry names are global and alphanumeric only, hence the suffix.
resource "random_string" "suffix" {
  length  = 6
  upper   = false
  special = false
}

resource "azurerm_container_registry" "this" {
  name                = "${replace(var.name, "-", "")}${random_string.suffix.result}"
  resource_group_name = azurerm_resource_group.this.name
  location            = azurerm_resource_group.this.location
  sku                 = "Basic"
  admin_enabled       = false
  tags                = local.tags
}
