variable "region" { type = string }
variable "name" {
  type    = string
  default = "refineryguard"
  validation {
    condition     = can(regex("^[a-z][a-z0-9-]{1,19}[a-z0-9]$", var.name))
    error_message = "Use 3 to 21 lowercase letters, digits or hyphens, starting with a letter."
  }
}
variable "vpc_cidr" {
  type    = string
  default = "10.42.0.0/16"
}
variable "db_instance_class" {
  type    = string
  default = "db.t4g.medium"
}
variable "core_image" { type = string }
variable "analytics_image" { type = string }
variable "certificate_arn" {
  type    = string
  default = null
}
variable "zone_id" {
  type    = string
  default = null
}
variable "api_hostname" {
  type    = string
  default = null
}
variable "web_origin" {
  type    = string
  default = null
  validation {
    condition     = var.web_origin == null || can(regex("^https://[a-z0-9.-]+$", var.web_origin))
    error_message = "Use a single HTTPS origin without a trailing slash."
  }
}
variable "analytics_token_secret_arn" {
  type    = string
  default = null
  validation {
    condition     = var.analytics_token_secret_arn == null || can(regex("^arn:[^:]+:secretsmanager:[^:]+:[0-9]{12}:secret:[^:]+$", var.analytics_token_secret_arn))
    error_message = "Use a complete Secrets Manager ARN or omit this value."
  }
}
variable "app_db_password_secret_arn" {
  type    = string
  default = null
  validation {
    condition     = var.app_db_password_secret_arn == null || can(regex("^arn:[^:]+:secretsmanager:[^:]+:[0-9]{12}:secret:[^:]+$", var.app_db_password_secret_arn))
    error_message = "Use a complete Secrets Manager ARN or omit this value."
  }
}
variable "workbook_import_token_secret_arn" {
  type        = string
  default     = null
  description = "ARN del token de importación de Excel para Core. Omitir para desactivar la carga."
  validation {
    condition     = var.workbook_import_token_secret_arn == null || can(regex("^arn:[^:]+:secretsmanager:[^:]+:[0-9]{12}:secret:[^:]+$", var.workbook_import_token_secret_arn))
    error_message = "Indica el ARN completo del secreto de importación o deja el valor sin definir."
  }
}
variable "gemini_secret_arn" {
  type    = string
  default = null
}
variable "gemini_model" {
  type    = string
  default = ""
}
variable "gemini_base_url" {
  type    = string
  default = "https://generativelanguage.googleapis.com/v1beta"
}
variable "bootstrap_password_secret_arn" {
  type    = string
  default = null
}
variable "bootstrap_username" {
  type    = string
  default = "admin"
}
variable "start_services" {
  type    = bool
  default = false
}
