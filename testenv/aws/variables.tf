variable "name" {
  description = "Prefix for every resource's name, and the value of the bh-e2e tag that marks them."
  type        = string
  default     = "bh-e2e"
}

variable "region" {
  description = "AWS region to create everything in."
  type        = string
  default     = "us-east-1"
}

variable "image_name" {
  description = "ECR repository name: the image bh pushes and deploys (DEST_IMAGE)."
  type        = string
  default     = "bh-e2e-app"
}

variable "enable_ecs" {
  description = "Create the ECS cluster and services (cheap: Fargate tasks only while running)."
  type        = bool
  default     = true
}

variable "enable_eks" {
  description = "Create the EKS cluster and node group (about $0.10/hour for the control plane plus the node; ~15 minutes to create)."
  type        = bool
  default     = true
}

variable "eks_node_instance_type" {
  description = "Instance type of the single EKS node."
  type        = string
  default     = "t3.medium"
}

variable "eks_admin_principal_arns" {
  description = "Extra IAM principals (users or roles) to give cluster-admin access to EKS. Whoever runs terraform gets it anyway."
  type        = list(string)
  default     = []
}

variable "env_tag" {
  description = "Value of the env tag on every resource (Kintsugi's tf-required-tags policy asks for env, owner and managed-by)."
  type        = string
  default     = "e2e"
}

variable "owner_tag" {
  description = "Value of the owner tag on every resource."
  type        = string
  default     = "ccn8-caleb"
}
