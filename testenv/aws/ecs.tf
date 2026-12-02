# ECS Fargate: one cluster with two services running the same task
# definition. bh-e2e-app is the "real" service (1 task); bh-e2e-app-pre is
# its pre-environment, idle at 0 tasks until a canary deploy.

resource "aws_ecs_cluster" "this" {
  count = var.enable_ecs ? 1 : 0
  name  = var.name
}

resource "aws_cloudwatch_log_group" "ecs" {
  count             = var.enable_ecs ? 1 : 0
  name              = "/${var.name}/ecs"
  retention_in_days = 1
}

data "aws_iam_policy_document" "ecs_tasks_assume" {
  statement {
    actions = ["sts:AssumeRole"]
    principals {
      type        = "Service"
      identifiers = ["ecs-tasks.amazonaws.com"]
    }
  }
}

# Lets ECS pull from ECR and write logs on the task's behalf.
resource "aws_iam_role" "ecs_execution" {
  count              = var.enable_ecs ? 1 : 0
  name               = "${var.name}-ecs-execution"
  assume_role_policy = data.aws_iam_policy_document.ecs_tasks_assume.json
}

resource "aws_iam_role_policy_attachment" "ecs_execution" {
  count      = var.enable_ecs ? 1 : 0
  role       = aws_iam_role.ecs_execution[0].name
  policy_arn = "arn:aws:iam::aws:policy/service-role/AmazonECSTaskExecutionRolePolicy"
}

# Outbound only: tasks pull images and send logs; nothing connects in.
resource "aws_security_group" "ecs" {
  count       = var.enable_ecs ? 1 : 0
  name        = "${var.name}-ecs"
  description = "bh e2e ECS tasks: outbound only"
  vpc_id      = aws_vpc.this.id
  egress {
    from_port   = 0
    to_port     = 0
    protocol    = "-1"
    cidr_blocks = ["0.0.0.0/0"]
  }
}

# The starting task definition. bh registers new revisions of it, so
# terraform ignores the services' task definition from then on.
resource "aws_ecs_task_definition" "app" {
  count                    = var.enable_ecs ? 1 : 0
  family                   = var.image_name
  requires_compatibilities = ["FARGATE"]
  network_mode             = "awsvpc"
  cpu                      = "256"
  memory                   = "512"
  execution_role_arn       = aws_iam_role.ecs_execution[0].arn
  container_definitions = jsonencode([{
    name         = var.image_name
    image        = "public.ecr.aws/nginx/nginx:stable-alpine"
    essential    = true
    portMappings = [{ containerPort = 80, protocol = "tcp" }]
    logConfiguration = {
      logDriver = "awslogs"
      options = {
        awslogs-group         = aws_cloudwatch_log_group.ecs[0].name
        awslogs-region        = var.region
        awslogs-stream-prefix = "app"
      }
    }
  }])
}

locals {
  ecs_services = { main = { suffix = "", desired = 1 }, pre = { suffix = "-pre", desired = 0 } }
}

resource "aws_ecs_service" "app" {
  for_each        = var.enable_ecs ? local.ecs_services : {}
  name            = "${var.image_name}${each.value.suffix}"
  cluster         = aws_ecs_cluster.this[0].id
  task_definition = aws_ecs_task_definition.app[0].arn
  desired_count   = each.value.desired
  launch_type     = "FARGATE"

  network_configuration {
    subnets          = aws_subnet.public[*].id
    security_groups  = [aws_security_group.ecs[0].id]
    assign_public_ip = true # to reach ECR without a NAT gateway
  }

  # Lets bh see failed rollouts (rolloutState FAILED) instead of waiting
  # for its timeout, and puts the old revision back.
  deployment_circuit_breaker {
    enable   = true
    rollback = true
  }

  # bh changes these; terraform shouldn't put them back.
  lifecycle {
    ignore_changes = [task_definition, desired_count]
  }
}
