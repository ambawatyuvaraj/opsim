resource "aws_sns_topic" "shipments" {
  name = "acme-shipment-updates"
}

resource "aws_sqs_queue" "tracking" {
  name = "acme-tracking-inbox"
}

resource "aws_sns_topic_subscription" "tracking" {
  topic_arn            = aws_sns_topic.shipments.arn
  protocol             = "sqs"
  endpoint             = aws_sqs_queue.tracking.arn
  raw_message_delivery = true
}

output "topic_arn" {
  value = aws_sns_topic.shipments.arn
}

output "queue_url" {
  value = aws_sqs_queue.tracking.url
}
