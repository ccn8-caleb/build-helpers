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

data "aws_availability_zones" "available" {
  state = "available"
}

data "aws_caller_identity" "current" {}

locals {
  # Two zones: EKS requires subnets in at least two.
  azs = slice(data.aws_availability_zones.available.names, 0, 2)
}

# A small VPC with public subnets only. Tasks and nodes get public IPs to
# reach ECR, so there's no NAT gateway to pay for. Nothing listens publicly:
# the security groups allow no inbound traffic from the internet.
resource "aws_vpc" "this" {
  cidr_block           = "10.42.0.0/16"
  enable_dns_support   = true
  enable_dns_hostnames = true
  tags                 = { Name = var.name }
}

resource "aws_internet_gateway" "this" {
  vpc_id = aws_vpc.this.id
  tags   = { Name = var.name }
}

resource "aws_subnet" "public" {
  count                   = length(local.azs)
  vpc_id                  = aws_vpc.this.id
  availability_zone       = local.azs[count.index]
  cidr_block              = cidrsubnet(aws_vpc.this.cidr_block, 8, count.index)
  map_public_ip_on_launch = true
  tags = {
    Name                     = "${var.name}-public-${local.azs[count.index]}"
    "kubernetes.io/role/elb" = "1"
  }
}

resource "aws_route_table" "public" {
  vpc_id = aws_vpc.this.id
  route {
    cidr_block = "0.0.0.0/0"
    gateway_id = aws_internet_gateway.this.id
  }
  tags = { Name = "${var.name}-public" }
}

resource "aws_route_table_association" "public" {
  count          = length(aws_subnet.public)
  subnet_id      = aws_subnet.public[count.index].id
  route_table_id = aws_route_table.public.id
}

# The registry bh release push pushes to. force_delete lets destroy remove
# it with the test images still in it.
resource "aws_ecr_repository" "app" {
  name                 = var.image_name
  image_tag_mutability = "MUTABLE"
  force_delete         = true
}
