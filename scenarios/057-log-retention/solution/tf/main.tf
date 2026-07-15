resource "aws_cloudwatch_log_group" "checkout" {
  name              = "/acme/services/checkout"
  retention_in_days = 30

  tags = {
    Team = "checkout"
  }
}

resource "aws_cloudwatch_log_group" "payments" {
  name              = "/acme/services/payments"
  retention_in_days = 30

  tags = {
    Team = "payments"
  }
}

output "log_groups" {
  value = [
    aws_cloudwatch_log_group.checkout.name,
    aws_cloudwatch_log_group.payments.name,
  ]
}
