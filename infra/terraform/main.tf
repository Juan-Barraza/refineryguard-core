terraform {
  required_version = ">= 1.10, < 2.0"
  required_providers {
    aws = { source = "hashicorp/aws", version = "~> 6.0" }
  }
  backend "s3" {}
}
provider "aws" {
  region = var.region
  default_tags { tags = { Project = var.name, Environment = "production" } }
}

module "vpc" {
  source = "./modules/vpc"
  name   = var.name
  cidr   = var.vpc_cidr
}
module "rds" {
  source         = "./modules/rds"
  name           = var.name
  subnets        = module.vpc.private_subnets
  security_group = aws_security_group.service["rds"].id
  instance_class = var.db_instance_class
}
module "secrets" {
  source = "./modules/secrets"
  name   = var.name
  existing_arns = {
    analytics-token = var.analytics_token_secret_arn
    app-db-password = var.app_db_password_secret_arn
  }
}

resource "aws_security_group" "service" {
  for_each    = toset(["alb", "core", "analytics", "rds", "migrate"])
  name        = "${var.name}-${each.key}"
  description = "Network access for ${each.key}"
  vpc_id      = module.vpc.id
}
locals {
  links = {
    core         = { from = "alb", to = "core", port = 8080 }
    analytics    = { from = "core", to = "analytics", port = 8001 }
    db_runtime   = { from = "core", to = "rds", port = 5432 }
    db_migration = { from = "migrate", to = "rds", port = 5432 }
  }
  db_environment = {
    DB_HOST    = module.rds.host, DB_NAME = module.rds.database, DB_PORT = "5432"
    DB_SSLMODE = "verify-full", DB_SSLROOTCERT = "/etc/ssl/certs/rds-global.pem"
  }
  core_environment = merge(local.db_environment, {
    DB_USER       = "rg_app"
    ANALYTICS_URL = "http://analytics.${aws_service_discovery_private_dns_namespace.this.name}:8001"
  })
  core_secrets = { DB_PASSWORD = module.secrets.arns["app-db-password"], ANALYTICS_TOKEN = module.secrets.arns["analytics-token"] }
  api_secrets = merge(local.core_secrets, var.workbook_import_token_secret_arn == null ? {} : {
    WORKBOOK_IMPORT_TOKEN = var.workbook_import_token_secret_arn
  })
  desired      = var.start_services ? 2 : 0
  use_https    = var.certificate_arn != null && trimspace(var.certificate_arn) != ""
  use_hostname = var.api_hostname != null && trimspace(var.api_hostname) != ""
  use_route53  = local.use_hostname && var.zone_id != null && trimspace(var.zone_id) != ""
}
resource "aws_vpc_security_group_ingress_rule" "https" {
  count             = local.use_https ? 1 : 0
  security_group_id = aws_security_group.service["alb"].id
  ip_protocol       = "tcp"
  from_port         = 443
  to_port           = 443
  cidr_ipv4         = "0.0.0.0/0"
}
resource "aws_vpc_security_group_ingress_rule" "http" {
  count             = local.use_https ? 0 : 1
  security_group_id = aws_security_group.service["alb"].id
  ip_protocol       = "tcp"
  from_port         = 80
  to_port           = 80
  cidr_ipv4         = "0.0.0.0/0"
}
resource "aws_vpc_security_group_ingress_rule" "link" {
  for_each                     = local.links
  security_group_id            = aws_security_group.service[each.value.to].id
  referenced_security_group_id = aws_security_group.service[each.value.from].id
  ip_protocol                  = "tcp"
  from_port                    = each.value.port
  to_port                      = each.value.port
}
resource "aws_vpc_security_group_egress_rule" "link" {
  for_each                     = local.links
  security_group_id            = aws_security_group.service[each.value.from].id
  referenced_security_group_id = aws_security_group.service[each.value.to].id
  ip_protocol                  = "tcp"
  from_port                    = each.value.port
  to_port                      = each.value.port
}
resource "aws_vpc_security_group_egress_rule" "https" {
  for_each          = toset(["core", "analytics", "migrate"])
  security_group_id = aws_security_group.service[each.key].id
  ip_protocol       = "tcp"
  from_port         = 443
  to_port           = 443
  cidr_ipv4         = "0.0.0.0/0"
}
resource "aws_lb" "this" {
  name                       = var.name
  load_balancer_type         = "application"
  subnets                    = module.vpc.public_subnets
  security_groups            = [aws_security_group.service["alb"].id]
  drop_invalid_header_fields = true
}
resource "aws_lb_target_group" "core" {
  name        = "${var.name}-core"
  port        = 8080
  protocol    = "HTTP"
  target_type = "ip"
  vpc_id      = module.vpc.id
  health_check {
    path    = "/readyz"
    matcher = "200"
  }
}
resource "aws_lb_listener" "https" {
  count             = local.use_https ? 1 : 0
  load_balancer_arn = aws_lb.this.arn
  port              = 443
  protocol          = "HTTPS"
  certificate_arn   = var.certificate_arn
  ssl_policy        = "ELBSecurityPolicy-TLS13-1-2-2021-06"
  default_action {
    type = "fixed-response"
    fixed_response {
      content_type = "text/plain"
      status_code  = "404"
    }
  }
}
resource "aws_lb_listener" "http" {
  count             = local.use_https ? 0 : 1
  load_balancer_arn = aws_lb.this.arn
  port              = 80
  protocol          = "HTTP"
  default_action {
    type = "fixed-response"
    fixed_response {
      content_type = "text/plain"
      status_code  = "404"
    }
  }
}
resource "aws_lb_listener_rule" "api" {
  listener_arn = local.use_https ? aws_lb_listener.https[0].arn : aws_lb_listener.http[0].arn
  action {
    type             = "forward"
    target_group_arn = aws_lb_target_group.core.arn
  }
  dynamic "condition" {
    for_each = local.use_hostname ? [var.api_hostname] : []
    content {
      host_header { values = [condition.value] }
    }
  }
  condition {
    path_pattern { values = ["/api/v1/*", "/readyz", "/healthz"] }
  }
}
resource "aws_route53_record" "api" {
  count   = local.use_route53 ? 1 : 0
  zone_id = var.zone_id
  name    = var.api_hostname
  type    = "A"
  alias {
    name                   = aws_lb.this.dns_name
    zone_id                = aws_lb.this.zone_id
    evaluate_target_health = true
  }
}
resource "aws_ecs_cluster" "this" {
  name = var.name
  setting {
    name  = "containerInsights"
    value = "enabled"
  }
}
resource "aws_service_discovery_private_dns_namespace" "this" {
  name = "${var.name}.internal"
  vpc  = module.vpc.id
}
resource "aws_service_discovery_service" "analytics" {
  name = "analytics"
  dns_config {
    namespace_id   = aws_service_discovery_private_dns_namespace.this.id
    routing_policy = "MULTIVALUE"
    dns_records {
      ttl  = 10
      type = "A"
    }
  }
}
module "analytics" {
  source         = "./modules/ecs"
  name           = "${var.name}-analytics"
  cluster        = aws_ecs_cluster.this.arn
  region         = var.region
  subnets        = module.vpc.private_subnets
  security_group = aws_security_group.service["analytics"].id
  image          = var.analytics_image
  desired_count  = local.desired
  port           = 8001
  use_registry   = true
  registry       = aws_service_discovery_service.analytics.arn
  healthcheck    = ["CMD", "python", "-c", "from urllib.request import urlopen; urlopen('http://127.0.0.1:8001/readyz', timeout=3).close()"]
  environment = merge({ LLM_ENABLED = "0", LLM_ALLOW_CHALLENGE = "0" },
  var.gemini_secret_arn == null ? {} : { LLM_ENABLED = "1", LLM_BASE_URL = var.gemini_base_url, LLM_MODEL = var.gemini_model })
  secrets = merge({ ANALYTICS_TOKEN = module.secrets.arns["analytics-token"] },
  var.gemini_secret_arn == null ? {} : { LLM_API_KEY = var.gemini_secret_arn })
  secret_arns = toset(values(merge({ token = module.secrets.arns["analytics-token"] },
  var.gemini_secret_arn == null ? {} : { gemini = var.gemini_secret_arn })))
}
module "core" {
  source            = "./modules/ecs"
  name              = "${var.name}-core"
  cluster           = aws_ecs_cluster.this.arn
  region            = var.region
  subnets           = module.vpc.private_subnets
  security_group    = aws_security_group.service["core"].id
  image             = var.core_image
  desired_count     = local.desired
  port              = 8080
  use_load_balancer = true
  target_group      = aws_lb_target_group.core.arn
  environment = merge(local.core_environment, {
    HTTP_ADDR          = "0.0.0.0:8080"
    AUTH_COOKIE_SECURE = local.use_https ? "true" : "false"
    AUTH_WEB_ORIGIN    = var.web_origin == null ? "" : var.web_origin
  })
  secrets     = local.api_secrets
  secret_arns = toset(values(local.api_secrets))
  depends_on  = [aws_lb_listener_rule.api, aws_vpc_security_group_ingress_rule.link]
}
module "worker" {
  source         = "./modules/ecs"
  name           = "${var.name}-worker"
  cluster        = aws_ecs_cluster.this.arn
  region         = var.region
  subnets        = module.vpc.private_subnets
  security_group = aws_security_group.service["core"].id
  image          = var.core_image
  desired_count  = var.start_services ? 1 : 0
  entrypoint     = ["/app/refineryguard-worker"]
  environment    = local.core_environment
  secrets        = local.core_secrets
  secret_arns    = toset(values(local.core_secrets))
}
module "migrate" {
  source         = "./modules/ecs"
  name           = "${var.name}-migrate"
  cluster        = aws_ecs_cluster.this.arn
  region         = var.region
  subnets        = module.vpc.private_subnets
  security_group = aws_security_group.service["migrate"].id
  image          = var.core_image
  entrypoint     = ["/bin/sh", "/app/migrate.sh"]
  environment    = merge(local.db_environment, { DB_USER = "rg_migrator", BOOTSTRAP_USERNAME = var.bootstrap_username })
  secrets = merge({
    DB_PASSWORD = "${module.rds.master_secret}:password::", APP_DB_PASSWORD = module.secrets.arns["app-db-password"]
  }, var.bootstrap_password_secret_arn == null ? {} : { AUTH_DEMO_PASSWORD = var.bootstrap_password_secret_arn })
  secret_arns = toset(concat([module.rds.master_secret, module.secrets.arns["app-db-password"]],
  var.bootstrap_password_secret_arn == null ? [] : [var.bootstrap_password_secret_arn]))
}

output "service_secret_arns" { value = module.secrets.arns }
output "alb_dns_name" { value = aws_lb.this.dns_name }
output "api_origin" {
  value = local.use_https ? (local.use_hostname ? "https://${var.api_hostname}" : "https://${aws_lb.this.dns_name}") : "http://${aws_lb.this.dns_name}"
}
output "cluster" { value = aws_ecs_cluster.this.name }
output "migration_task" { value = module.migrate.task_definition }
output "migration_network" {
  value = jsonencode({ awsvpcConfiguration = {
    subnets        = module.vpc.private_subnets
    securityGroups = [aws_security_group.service["migrate"].id]
    assignPublicIp = "DISABLED"
  } })
}
