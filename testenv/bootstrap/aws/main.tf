# One-time setup for running the AWS end-to-end tests from GitHub Actions:
# an IAM role the e2e workflow assumes through OIDC, so no AWS keys are
# stored in GitHub. Apply it once, by hand, with an admin identity, then
# store the role ARN as the repository variable E2E_AWS_ROLE_ARN.
# See docs/guides/reference-environments.md#running-from-github-actions.

terraform {
  required_version = ">= 1.9"
  required_providers {
    aws = { source = "hashicorp/aws", version = "~> 6.74" }
  }
}

provider "aws" {
  region = var.region
  # Not tagged bh-e2e: these are permanent, and the leftover check lists everything tagged bh-e2e.
  default_tags {
    tags = { "managed-by" = "terraform", "env" = var.env_tag, "owner" = var.owner_tag }
  }
}

variable "region" {
  description = "Region for the provider; IAM is global."
  type        = string
  default     = "us-east-1"
}

variable "repository" {
  description = "GitHub repository allowed to assume the role, as owner/name."
  type        = string
  default     = "ccn8-caleb/build-helpers"
}

variable "environment" {
  description = "GitHub environment the e2e jobs run in. Only jobs in it can assume the role."
  type        = string
  default     = "e2e"
}

variable "name" {
  description = "Prefix of the test environment's resources (testenv/aws's name). The role can only manage IAM roles with this prefix."
  type        = string
  default     = "bh-e2e"
}

variable "env_tag" {
  description = "Value of the env tag on the bootstrap's resources (Kintsugi's tf-required-tags policy asks for env, owner and managed-by)."
  type        = string
  default     = "e2e"
}

variable "owner_tag" {
  description = "Value of the owner tag on the bootstrap's resources."
  type        = string
  default     = "ccn8-caleb"
}

variable "openbao_engine" {
  description = "Create the IAM user that an OpenBao AWS secrets engine uses to hand out short-lived credentials for this role, for local runs (docs/guides/reference-environments.md#local-credentials-from-openbao)."
  type        = bool
  default     = true
}

variable "create_oidc_provider" {
  description = "Create the GitHub OIDC provider. Set false if the account already has one for token.actions.githubusercontent.com."
  type        = bool
  default     = true
}

data "aws_caller_identity" "current" {}

locals {
  account = data.aws_caller_identity.current.account_id
}

# The role and the account's GitHub OIDC provider come from terraform-nexus.
# Only jobs in the repository's e2e environment can assume the role, and,
# when openbao_engine is on, the OpenBao engine's IAM user (for local runs).
# It can manage what testenv/aws creates and destroys: a VPC, ECR, ECS, EKS
# and logs, through AWS managed policies for those services, plus the
# inline policy below.
module "e2e_role" {
  source               = "git::https://github.com/ccn8-caleb/terraform-nexus.git//modules/aws/github-oidc-role?ref=v0.1.0"
  role_name            = "${var.name}-github-e2e"
  subjects             = ["repo:${var.repository}:environment:${var.environment}"]
  extra_trusted_arns   = var.openbao_engine ? [aws_iam_user.openbao[0].arn] : []
  max_session_duration = 3 * 3600 # long enough to create EKS, test and destroy
  create_oidc_provider = var.create_oidc_provider
  managed_policy_arns = [
    "arn:aws:iam::aws:policy/AmazonVPCFullAccess",
    "arn:aws:iam::aws:policy/AmazonEC2ContainerRegistryFullAccess",
    "arn:aws:iam::aws:policy/AmazonECS_FullAccess",
    "arn:aws:iam::aws:policy/CloudWatchLogsFullAccess",
  ]
}

# Before the module, these were resources here. Without these blocks the
# next apply would replace the role and the OIDC provider.
moved {
  from = aws_iam_openid_connect_provider.github
  to   = module.e2e_role.aws_iam_openid_connect_provider.github
}

moved {
  from = aws_iam_role.e2e
  to   = module.e2e_role.aws_iam_role.this
}

moved {
  from = aws_iam_role_policy_attachment.services
  to   = module.e2e_role.aws_iam_role_policy_attachment.managed
}

# EKS has no broad managed policy for creating clusters, and IAM is kept to
# the test environment's own roles (prefixed with var.name).
data "aws_iam_policy_document" "e2e" {
  statement {
    sid       = "EKS"
    actions   = ["eks:*"]
    resources = ["*"]
  }
  statement {
    sid = "NodeGroupInstances"
    actions = [
      "ec2:RunInstances", "ec2:CreateLaunchTemplate", "ec2:CreateLaunchTemplateVersion",
      "ec2:DeleteLaunchTemplate", "ec2:DescribeLaunchTemplates", "ec2:DescribeLaunchTemplateVersions",
      "ec2:DescribeInstances", "ec2:DescribeInstanceTypes", "ec2:DescribeImages",
      "ec2:CreateTags", "ec2:TerminateInstances",
    ]
    resources = ["*"]
  }
  statement {
    sid = "OwnRoles"
    actions = [
      "iam:CreateRole", "iam:DeleteRole", "iam:GetRole", "iam:TagRole", "iam:UntagRole",
      "iam:UpdateAssumeRolePolicy", "iam:AttachRolePolicy", "iam:DetachRolePolicy",
      "iam:ListAttachedRolePolicies", "iam:ListRolePolicies", "iam:ListInstanceProfilesForRole",
      "iam:PassRole",
    ]
    resources = ["arn:aws:iam::${local.account}:role/${var.name}-*"]
  }
  statement {
    sid       = "ServiceLinkedRoles"
    actions   = ["iam:CreateServiceLinkedRole", "iam:GetRole"]
    resources = ["arn:aws:iam::${local.account}:role/aws-service-role/*"]
  }
  statement {
    sid       = "ReadIdentity"
    actions   = ["sts:GetCallerIdentity", "iam:GetOpenIDConnectProvider", "iam:ListOpenIDConnectProviders"]
    resources = ["*"]
  }
}

resource "aws_iam_role_policy" "e2e" {
  name   = "${var.name}-e2e"
  role   = module.e2e_role.role_name
  policy = data.aws_iam_policy_document.e2e.json
}

output "E2E_AWS_ROLE_ARN" {
  description = "Set this as the repository variable E2E_AWS_ROLE_ARN."
  value       = module.e2e_role.role_arn
}

# The OpenBao AWS engine's identity. It can do two things: assume the e2e
# role (so OpenBao hands out 1-3 hour credentials for it), and rotate its
# own access key (OpenBao does this right after you give it the first key,
# so only OpenBao knows the key in use).
resource "aws_iam_user" "openbao" {
  count = var.openbao_engine ? 1 : 0
  name  = "${var.name}-openbao"
}

data "aws_iam_policy_document" "openbao" {
  count = var.openbao_engine ? 1 : 0
  statement {
    sid       = "AssumeTheE2ERole"
    actions   = ["sts:AssumeRole"]
    resources = [module.e2e_role.role_arn]
  }
  statement {
    sid       = "RotateOwnKey"
    actions   = ["iam:GetUser", "iam:ListAccessKeys", "iam:CreateAccessKey", "iam:DeleteAccessKey"]
    resources = [aws_iam_user.openbao[0].arn]
  }
}

resource "aws_iam_user_policy" "openbao" {
  count  = var.openbao_engine ? 1 : 0
  name   = "${var.name}-openbao"
  user   = aws_iam_user.openbao[0].name
  policy = data.aws_iam_policy_document.openbao[0].json
}

output "OPENBAO_AWS_USER" {
  description = "The OpenBao engine's IAM user: create its first access key and pipe it to baosetup -aws-root."
  value       = var.openbao_engine ? aws_iam_user.openbao[0].name : null
}

