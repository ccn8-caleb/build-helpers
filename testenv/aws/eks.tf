# EKS: a cluster with one managed node in the public subnets. Whoever runs
# terraform (you, or the CI role) becomes its admin, which is what the e2e
# run needs. The Kubernetes objects (namespace and deployments) aren't
# created here: the e2e runner applies testenv/k8s/app.yaml, the same
# manifest it uses on AKS, after fetching credentials with bh.
module "eks" {
  source               = "git::https://github.com/ccn8-caleb/terraform-nexus.git//modules/aws/eks?ref=v0.1.0"
  count                = var.enable_eks ? 1 : 0
  name                 = var.name
  subnet_ids           = module.network.subnet_ids
  node_instance_type   = var.eks_node_instance_type
  admin_principal_arns = var.eks_admin_principal_arns
}
