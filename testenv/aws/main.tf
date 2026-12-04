# Reference environment on AWS for bh's end-to-end tests: an ECR registry,
# an ECS Fargate cluster with a service and its pre-environment, and an EKS
# cluster. Built to be created, tested against and destroyed in one go.
# See docs/guides/reference-environments.md.

terraform {
  required_version = ">= 1.9"
  required_providers {
    aws = { source = "hashicorp/aws", version = "~> 6.74" }
  }
}

provider "aws" {
  region = var.region
  default_tags {
    tags = { "bh-e2e" = var.name, "managed-by" = "terraform", "env" = var.env_tag, "owner" = var.owner_tag }
  }
}

data "aws_caller_identity" "current" {}

# The network, ECS and EKS come from terraform-nexus's modules, pinned to a
# release (docs/guides/reference-environments.md#where-the-terraform-comes-from).
# What's only for bh's tests stays here: the registry, the app and its
# pre-environment, and the names the e2e role's permissions expect.

# A small VPC with public subnets in two zones (EKS needs two). Tasks and
# nodes get public IPs to reach ECR, so there's no NAT gateway to pay for.
# Nothing listens publicly: the security groups allow no inbound traffic
# from the internet.
module "network" {
  source      = "git::https://github.com/ccn8-caleb/terraform-nexus.git//modules/aws/network-public?ref=v0.1.0"
  name        = var.name
  cidr_block  = "10.42.0.0/16"
  az_count    = 2
  subnet_tags = { "kubernetes.io/role/elb" = "1" }
}

# The registry bh release push pushes to. force_delete lets destroy remove
# it with the test images still in it.
resource "aws_ecr_repository" "app" {
  name                 = var.image_name
  image_tag_mutability = "MUTABLE"
  force_delete         = true
}
