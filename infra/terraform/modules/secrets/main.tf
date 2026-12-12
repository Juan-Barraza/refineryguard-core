variable "name" { type = string }
variable "existing_arns" { type = map(string) }

resource "aws_secretsmanager_secret" "service" {
  for_each = { for key, arn in var.existing_arns : key => arn if arn == null }
  name     = "${var.name}/${each.key}"
}

output "arns" {
  value = {
    for key, arn in var.existing_arns : key => arn != null ? arn : aws_secretsmanager_secret.service[key].arn
  }
}
