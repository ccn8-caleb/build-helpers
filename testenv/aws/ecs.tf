# ECS Fargate: one cluster with two services running the same task
# definition. bh-e2e-app is the "real" service (1 task); bh-e2e-app-pre is
# its pre-environment, idle at 0 tasks until a canary deploy. bh registers
# new task definition revisions and scales the services; the module leaves
# both to it.
module "ecs" {
  source             = "git::https://github.com/ccn8-caleb/terraform-nexus.git//modules/aws/ecs-fargate?ref=v0.1.0"
  count              = var.enable_ecs ? 1 : 0
  name               = var.name
  vpc_id             = module.network.vpc_id
  subnet_ids         = module.network.subnet_ids
  assign_public_ip   = true # to reach ECR without a NAT gateway
  family             = var.image_name
  log_retention_days = 1
  services = {
    (var.image_name)        = { desired_count = 1 }
    "${var.image_name}-pre" = { desired_count = 0 }
  }
}
