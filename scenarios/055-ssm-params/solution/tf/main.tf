resource "aws_ssm_parameter" "db_url" {
  name  = "/acme/payments/db_url"
  type  = "String"
  value = "postgres://payments.internal:5432/payments"
}

resource "aws_ssm_parameter" "timeout_ms" {
  name  = "/acme/payments/timeout_ms"
  type  = "String"
  value = "2500"
}

resource "aws_ssm_parameter" "api_key" {
  name  = "/acme/payments/api_key"
  type  = "SecureString"
  value = "synthetic-sandbox-key-not-real"
}

output "parameters" {
  value = [
    aws_ssm_parameter.db_url.name,
    aws_ssm_parameter.timeout_ms.name,
    aws_ssm_parameter.api_key.name,
  ]
}
