resource "aws_kinesis_stream" "clicks" {
  name             = "acme-clickstream"
  shard_count      = 2
  retention_period = 48

  stream_mode_details {
    stream_mode = "PROVISIONED"
  }

  tags = {
    domain = "personalization"
  }
}

output "stream_arn" {
  value = aws_kinesis_stream.clicks.arn
}
