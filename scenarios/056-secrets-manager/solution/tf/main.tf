resource "aws_secretsmanager_secret" "signing" {
  name                    = "acme/webhooks/signing"
  recovery_window_in_days = 7

  tags = {
    rotation = "pending"
    Team     = "platform"
  }
}

resource "aws_secretsmanager_secret_version" "signing" {
  secret_id     = aws_secretsmanager_secret.signing.id
  secret_string = "synthetic-signing-key-v1"
}

output "secret_arn" {
  value = aws_secretsmanager_secret.signing.arn
}
