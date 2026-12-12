variable "name" { type = string }
variable "cluster" { type = string }
variable "region" { type = string }
variable "subnets" { type = list(string) }
variable "security_group" { type = string }
variable "image" { type = string }
variable "environment" { type = map(string) }
variable "secrets" { type = map(string) }
variable "secret_arns" { type = set(string) }
variable "entrypoint" {
  type    = list(string)
  default = null
}
variable "port" {
  type    = number
  default = null
}
variable "healthcheck" {
  type    = list(string)
  default = null
}
variable "desired_count" {
  type    = number
  default = null
}
variable "use_load_balancer" {
  type    = bool
  default = false
}
variable "use_registry" {
  type    = bool
  default = false
}
variable "target_group" {
  type    = string
  default = null
}
variable "registry" {
  type    = string
  default = null
}
resource "aws_cloudwatch_log_group" "this" {
  name              = "/ecs/${var.name}"
  retention_in_days = 30
}
resource "aws_iam_role" "execution" {
  name = "${var.name}-execution"
  assume_role_policy = jsonencode({
    Version   = "2012-10-17"
    Statement = [{ Effect = "Allow", Principal = { Service = "ecs-tasks.amazonaws.com" }, Action = "sts:AssumeRole" }]
  })
}
resource "aws_iam_role_policy_attachment" "execution" {
  role       = aws_iam_role.execution.name
  policy_arn = "arn:aws:iam::aws:policy/service-role/AmazonECSTaskExecutionRolePolicy"
}
resource "aws_iam_role_policy" "secrets" {
  role = aws_iam_role.execution.name
  policy = jsonencode({
    Version   = "2012-10-17"
    Statement = [{ Effect = "Allow", Action = "secretsmanager:GetSecretValue", Resource = var.secret_arns }]
  })
}
resource "aws_ecs_task_definition" "this" {
  family                   = var.name
  network_mode             = "awsvpc"
  requires_compatibilities = ["FARGATE"]
  cpu                      = "512"
  memory                   = "1024"
  execution_role_arn       = aws_iam_role.execution.arn
  container_definitions = jsonencode([merge({
    name        = "app", image = var.image, essential = true, stopTimeout = 30
    environment = [for k, v in var.environment : { name = k, value = v }]
    secrets     = [for k, v in var.secrets : { name = k, valueFrom = v }]
    logConfiguration = {
      logDriver = "awslogs"
      options   = { awslogs-group = aws_cloudwatch_log_group.this.name, awslogs-region = var.region, awslogs-stream-prefix = "app" }
    }
    }, var.entrypoint == null ? {} : { entryPoint = var.entrypoint },
    var.port == null ? {} : { portMappings = [{ containerPort = var.port, protocol = "tcp" }] },
  var.healthcheck == null ? {} : { healthCheck = { command = var.healthcheck, interval = 30, timeout = 5, retries = 3, startPeriod = 30 } })])
  depends_on = [aws_iam_role_policy_attachment.execution, aws_iam_role_policy.secrets]
}
resource "aws_ecs_service" "this" {
  count                 = var.desired_count == null ? 0 : 1
  name                  = var.name
  cluster               = var.cluster
  task_definition       = aws_ecs_task_definition.this.arn
  desired_count         = var.desired_count
  launch_type           = "FARGATE"
  platform_version      = "1.4.0"
  wait_for_steady_state = true
  deployment_circuit_breaker {
    enable   = true
    rollback = true
  }
  network_configuration {
    subnets          = var.subnets
    security_groups  = [var.security_group]
    assign_public_ip = false
  }
  dynamic "load_balancer" {
    for_each = var.use_load_balancer ? [var.target_group] : []
    content {
      target_group_arn = load_balancer.value
      container_name   = "app"
      container_port   = var.port
    }
  }
  dynamic "service_registries" {
    for_each = var.use_registry ? [var.registry] : []
    content { registry_arn = service_registries.value }
  }
}
output "task_definition" { value = aws_ecs_task_definition.this.arn }
