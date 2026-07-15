#!/usr/bin/env python3
"""Catalog wave 2 part 4 — INFRA IaC stories on LocalStack (051-060).
Each: seeded repo w/ pre-wired provider.tf, story ticket with acceptance
criteria, solution/tf/main.tf (harness applies it in the jump), exec-probe
verification via the real aws CLI, repo-check for the codified module."""
import importlib.util
import os as _os
spec = importlib.util.spec_from_file_location("g1",
    _os.path.join(_os.path.dirname(_os.path.abspath(__file__)), "lib.py"))
g = importlib.util.module_from_spec(spec); spec.loader.exec_module(g)
emit = g.emit
P = ("INFRA", "Infrastructure & Platforms")

PROVIDER_TF = '''terraform {
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 5.70"
    }
  }
}

variable "aws_endpoint" {
  description = "Acme cloud sandbox endpoint (injected as TF_VAR_aws_endpoint)"
  type        = string
}

provider "aws" {
  region                      = "us-east-1"
  access_key                  = "test"
  secret_key                  = "test"
  s3_use_path_style           = true
  skip_credentials_validation = true
  skip_metadata_api_check     = true
  skip_requesting_account_id  = true

  endpoints {
    s3             = var.aws_endpoint
    dynamodb       = var.aws_endpoint
    sqs            = var.aws_endpoint
    sns            = var.aws_endpoint
    iam            = var.aws_endpoint
    sts            = var.aws_endpoint
    ssm            = var.aws_endpoint
    secretsmanager = var.aws_endpoint
    logs           = var.aws_endpoint
    cloudwatch     = var.aws_endpoint
    kinesis        = var.aws_endpoint
    kms            = var.aws_endpoint
  }
}
'''

PLACEHOLDER = '''# IaC story: the work happens in Terraform against the session's real
# cloud sandbox, not in this cluster.
apiVersion: v1
kind: Namespace
metadata:
  name: acme-platform
  labels: { app.kubernetes.io/part-of: opsim }
'''

def aws_probe(id, script):
    return {"id": id, "kind": "exec", "params": {
        "target": "jump", "command": script, "timeout_s": 20, "retries": 2}}

def repo_probe(repo, must, id):
    return {"id": id, "kind": "repo-check", "params": {
        "repo": repo, "file": "main.tf", "must_match": must}}

W_STORY = {"availability": 0.30, "mttr": 0.10, "infra_correctness": 0.25, "automation_quality": 0.35}

def story_body(as_a, want, so_that, workspace_note, criteria):
    crit = "\n".join(f"- {c}" for c in criteria)
    return f'''As a {as_a},
I want {want},
So that {so_that}.

Workspace: the `{workspace_note}` repo is seeded into your environment with a
pre-wired `provider.tf` (Acme cloud sandbox; `terraform` and `aws` CLI both
work from your shell). Write `main.tf`, apply it, verify it with the aws CLI,
push it.

Acceptance Criteria:
{crit}'''

def story(sid, key, repo, title, ticket_title, summary, as_a, want, so_that,
          criteria, main_tf, probes, hints, seed, minutes=40, level="mid",
          labels=None):
    return dict(sid=sid, title=title, level=level, minutes=minutes, project=P,
        issue_type="Story", key=key, prio="P2",
        labels=labels or ["terraform","aws","infrastructure"],
        ticket_title=ticket_title, summary=summary,
        body=story_body(as_a, want, so_that, repo, criteria),
        reporter="Platform Engineering Lead",
        tags=["terraform","iac","aws"], repo=repo, seed=seed, aws=True, no_obs=True,
        broken={"manifests/placeholder.yaml": PLACEHOLDER},
        repo_files={"provider.tf": PROVIDER_TF,
                    "README.md": f"# {repo}\n\nAcme cloud sandbox workspace ({key}). provider.tf is pre-wired;\nwrite main.tf per the ticket's acceptance criteria, apply, verify, push.\n"},
        solution={"tf/main.tf": main_tf},
        probes=probes, sym=[p["id"] for p in probes if p["kind"] == "exec"],
        root=[p["id"] for p in probes if p["kind"] == "repo-check"],
        weights=W_STORY, hints=hints)

S = []

# 051 — static assets bucket suite
S.append(story("051-assets-bucket", "INFRA-410", "assets-infra",
  "Provision the static-assets bucket with lifecycle and versioning",
  "INFRA-410: Provision versioned static-assets S3 bucket with 30-day noncurrent expiry",
  "A real S3 bucket the CDN team can trust: versioned, tagged, and self-cleaning.",
  "Platform Engineer", "the static-assets bucket provisioned as code with versioning and a lifecycle rule",
  "asset rollbacks are possible, storage does not grow unbounded, and the config is reproducible",
  ["S3 bucket `acme-static-assets` exists with versioning ENABLED.",
   "Lifecycle rule `expire-noncurrent` expires NONCURRENT versions after 30 days.",
   "Bucket tagged Team=platform.",
   "Module pushed to the repo (outputs: bucket name)."],
  '''resource "aws_s3_bucket" "assets" {
  bucket = "acme-static-assets"

  tags = {
    Team = "platform"
  }
}

resource "aws_s3_bucket_versioning" "assets" {
  bucket = aws_s3_bucket.assets.id

  versioning_configuration {
    status = "Enabled"
  }
}

resource "aws_s3_bucket_lifecycle_configuration" "assets" {
  bucket = aws_s3_bucket.assets.id

  rule {
    id     = "expire-noncurrent"
    status = "Enabled"

    filter {}

    noncurrent_version_expiration {
      noncurrent_days = 30
    }
  }
}

output "bucket" {
  value = aws_s3_bucket.assets.bucket
}
''',
  [aws_probe("assets-versioned", "aws s3api get-bucket-versioning --bucket acme-static-assets --output text | grep -q Enabled"),
   aws_probe("assets-lifecycle", "aws s3api get-bucket-lifecycle-configuration --bucket acme-static-assets --output json | grep -q expire-noncurrent"),
   repo_probe("assets-infra", r'aws_s3_bucket_lifecycle_configuration', "assets-code-in-repo")],
  ["Three resources in provider v5: bucket, versioning, lifecycle — separate resources, not inline blocks.",
   "Lifecycle rules need a filter block (even empty) and a status.",
   "Verify yourself: get-bucket-versioning and get-bucket-lifecycle-configuration.",
   "Push the module — unversioned infrastructure code is an oxymoron."], 3051))

# 052 — SQS work queue + DLQ
S.append(story("052-sqs-dlq", "INFRA-411", "queue-infra",
  "Stand up the order-events queue with a dead-letter queue",
  "INFRA-411: Provision SQS order-events queue with DLQ and redrive policy (maxReceive 5)",
  "Real queues with a real redrive policy — poison messages park in the DLQ instead of looping forever.",
  "Platform Engineer", "the order-events SQS queue provisioned with a dead-letter queue and redrive policy",
  "poison messages stop blocking consumers and are quarantined for inspection",
  ["Queue `acme-order-events` exists with VisibilityTimeout 60.",
   "DLQ `acme-order-events-dlq` exists with 14-day retention.",
   "Redrive policy on the main queue targets the DLQ with maxReceiveCount 5.",
   "Module pushed (outputs: both queue URLs)."],
  '''resource "aws_sqs_queue" "dlq" {
  name                      = "acme-order-events-dlq"
  message_retention_seconds = 1209600
}

resource "aws_sqs_queue" "orders" {
  name                       = "acme-order-events"
  visibility_timeout_seconds = 60

  redrive_policy = jsonencode({
    deadLetterTargetArn = aws_sqs_queue.dlq.arn
    maxReceiveCount     = 5
  })
}

output "queue_url" {
  value = aws_sqs_queue.orders.url
}

output "dlq_url" {
  value = aws_sqs_queue.dlq.url
}
''',
  [aws_probe("queue-exists", "aws sqs get-queue-url --queue-name acme-order-events --output text | grep -q order-events"),
   aws_probe("dlq-redrive", "aws sqs get-queue-attributes --queue-url $(aws sqs get-queue-url --queue-name acme-order-events --output text) --attribute-names RedrivePolicy --output json | grep -q maxReceiveCount"),
   repo_probe("queue-infra", r'redrive_policy[\s\S]*maxReceiveCount\s*=\s*5', "queue-code-in-repo")],
  ["Create the DLQ FIRST — the main queue's redrive policy references its ARN.",
   "redrive_policy is a JSON string; jsonencode keeps it honest.",
   "Verify with get-queue-attributes — the policy should echo back."], 3052))

# 053 — SNS fanout to SQS
S.append(story("053-sns-fanout", "INFRA-412", "fanout-infra",
  "Wire the shipment-updates fanout (SNS → SQS)",
  "INFRA-412: Provision shipment-updates SNS topic with SQS subscription for the tracking consumer",
  "Publish once, deliver everywhere: a real topic, a real queue, a real subscription between them.",
  "Platform Engineer", "the shipment-updates topic fanning out to the tracking team's queue",
  "producers publish once and new consumers subscribe without producer changes",
  ["Topic `acme-shipment-updates` exists.",
   "Queue `acme-tracking-inbox` exists and is SUBSCRIBED to the topic (protocol sqs).",
   "raw_message_delivery enabled on the subscription.",
   "Module pushed (outputs: topic arn, queue url)."],
  '''resource "aws_sns_topic" "shipments" {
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
''',
  [aws_probe("topic-exists", "aws sns list-topics --output text | grep -q acme-shipment-updates"),
   aws_probe("subscription-wired", "aws sns list-subscriptions-by-topic --topic-arn $(aws sns list-topics --query 'Topics[?contains(TopicArn, `acme-shipment-updates`)].TopicArn' --output text) --output json | grep -q tracking-inbox"),
   repo_probe("fanout-infra", r'aws_sns_topic_subscription', "fanout-code-in-repo")],
  ["Three resources: topic, queue, subscription. The subscription glues ARNs together.",
   "protocol is sqs and the ENDPOINT is the queue ARN, not URL.",
   "list-subscriptions-by-topic proves the wiring."], 3053))

# 054 — IAM deployer role
S.append(story("054-iam-deployer", "INFRA-413", "iam-infra",
  "Create the CI deployer role with a scoped inline policy",
  "INFRA-413: Provision ci-deployer IAM role assumable by the pipeline principal, S3-scoped policy",
  "Give the pipeline exactly the power it needs and not one action more.",
  "Platform Engineer", "a ci-deployer role with a trust policy for the pipeline and an inline policy scoped to the deploy bucket",
  "deploys stop running on personal credentials and the blast radius is bounded",
  ["Role `acme-ci-deployer` exists; trust policy allows sts:AssumeRole for the root principal (sandbox stand-in for the CI principal).",
   "Inline policy `deploy-policy` allows s3:PutObject/GetObject/ListBucket on acme-deploy-artifacts only.",
   "Artifacts bucket `acme-deploy-artifacts` provisioned in the same module.",
   "Module pushed (outputs: role arn)."],
  '''data "aws_caller_identity" "current" {}

resource "aws_s3_bucket" "artifacts" {
  bucket = "acme-deploy-artifacts"
}

resource "aws_iam_role" "deployer" {
  name = "acme-ci-deployer"

  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = { AWS = "arn:aws:iam::${data.aws_caller_identity.current.account_id}:root" }
      Action    = "sts:AssumeRole"
    }]
  })
}

resource "aws_iam_role_policy" "deploy" {
  name = "deploy-policy"
  role = aws_iam_role.deployer.id

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect   = "Allow"
      Action   = ["s3:PutObject", "s3:GetObject", "s3:ListBucket"]
      Resource = [aws_s3_bucket.artifacts.arn, "${aws_s3_bucket.artifacts.arn}/*"]
    }]
  })
}

output "role_arn" {
  value = aws_iam_role.deployer.arn
}
''',
  [aws_probe("role-exists", "aws iam get-role --role-name acme-ci-deployer --output json | grep -q AssumeRole"),
   aws_probe("policy-scoped", "aws iam get-role-policy --role-name acme-ci-deployer --policy-name deploy-policy --output json | grep -q deploy-artifacts"),
   repo_probe("iam-infra", r'aws_iam_role_policy', "iam-code-in-repo")],
  ["Two policies live on a role: who may ASSUME it (trust) and what it may DO (permissions). Don't conflate them.",
   "Scope Resource to the bucket ARN and its /* objects — never *.",
   "get-role shows trust; get-role-policy shows permissions. Verify both."], 3054, level="senior", minutes=45,
  labels=["terraform","aws","iam","least-privilege"]))

# 055 — SSM parameter tree
S.append(story("055-ssm-params", "INFRA-414", "config-infra",
  "Migrate payments config to the SSM parameter tree",
  "INFRA-414: Provision /acme/payments/* SSM parameters incl. SecureString for the API key",
  "Config out of env-var sprawl and into a real parameter store with a real encrypted secret.",
  "Platform Engineer", "the payments service configuration under /acme/payments/ in Parameter Store, secrets as SecureString",
  "config changes stop requiring redeploys and secrets stop living in plaintext manifests",
  ["Parameter `/acme/payments/db_url` (String) exists.",
   "Parameter `/acme/payments/timeout_ms` (String, value 2500) exists.",
   "Parameter `/acme/payments/api_key` is a SecureString and decrypts.",
   "Module pushed (outputs: parameter names list)."],
  '''resource "aws_ssm_parameter" "db_url" {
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
''',
  [aws_probe("params-exist", "aws ssm get-parameter --name /acme/payments/timeout_ms --output text | grep -q 2500"),
   aws_probe("securestring-decrypts", "aws ssm get-parameter --name /acme/payments/api_key --with-decryption --output json | grep -q SecureString"),
   repo_probe("config-infra", r'type\s*=\s*"SecureString"', "config-code-in-repo")],
  ["Parameter Store trees are just names with slashes — but consumers rely on the convention. Follow the ticket's paths exactly.",
   "SecureString encrypts at rest; reading it back needs --with-decryption.",
   "The sandbox key is synthetic by policy — real secrets never enter the simulator."], 3055))

# 056 — Secrets Manager
S.append(story("056-secrets-manager", "INFRA-415", "secrets-infra",
  "Move the webhook signing secret into Secrets Manager",
  "INFRA-415: Provision acme/webhooks/signing secret with rotation-ready tags and recovery window",
  "A real secret in a real secrets manager, staged for the rotation program.",
  "Platform Engineer", "the webhook signing secret managed in Secrets Manager with a 7-day recovery window",
  "the rotation program can adopt it and accidental deletion is survivable",
  ["Secret `acme/webhooks/signing` exists with a value set.",
   "recovery_window_in_days = 7.",
   "Tagged rotation=pending and Team=platform.",
   "Module pushed (outputs: secret arn)."],
  '''resource "aws_secretsmanager_secret" "signing" {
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
''',
  [aws_probe("secret-exists", "aws secretsmanager describe-secret --secret-id acme/webhooks/signing --output json | grep -q signing"),
   aws_probe("secret-has-value", "aws secretsmanager get-secret-value --secret-id acme/webhooks/signing --output json | grep -q synthetic-signing-key"),
   repo_probe("secrets-infra", r'aws_secretsmanager_secret_version', "secrets-code-in-repo")],
  ["Secret and secret VERSION are separate resources — the value lives on the version.",
   "recovery_window_in_days is the un-delete insurance; 0 means gone-forever.",
   "describe-secret for metadata, get-secret-value for the payload."], 3056,
  labels=["terraform","aws","secrets-management"]))

# 057 — log group retention
S.append(story("057-log-retention", "INFRA-416", "logging-infra",
  "Provision service log groups with enforced retention",
  "INFRA-416: Create CloudWatch log groups for checkout/payments with 30-day retention",
  "Unbounded log retention is an unbounded bill. Provision the groups with limits before the services ship.",
  "Platform Engineer", "log groups for the checkout and payments services with 30-day retention, tagged by team",
  "log storage costs stay bounded and ownership is traceable",
  ["Log group `/acme/services/checkout` exists with retentionInDays 30.",
   "Log group `/acme/services/payments` exists with retentionInDays 30.",
   "Both tagged Team appropriately (checkout, payments).",
   "Module pushed (outputs: group names)."],
  '''resource "aws_cloudwatch_log_group" "checkout" {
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
''',
  [aws_probe("checkout-lg", "aws logs describe-log-groups --log-group-name-prefix /acme/services/checkout --output json | grep -q '\"retentionInDays\": 30'"),
   aws_probe("payments-lg", "aws logs describe-log-groups --log-group-name-prefix /acme/services/payments --output json | grep -q payments"),
   repo_probe("logging-infra", r'retention_in_days\s*=\s*30', "logging-code-in-repo")],
  ["retention_in_days accepts specific values only (1,3,5,7,14,30,...) — 30 is on the list.",
   "describe-log-groups echoes retentionInDays; no retention key means 'never expire' — the expensive default."], 3057,
  level="junior", minutes=30))

# 058 — kinesis stream
S.append(story("058-kinesis-stream", "INFRA-417", "streaming-infra",
  "Provision the clickstream Kinesis stream",
  "INFRA-417: Create acme-clickstream Kinesis stream — 2 shards, 48h retention",
  "The personalization team needs a real stream with sized capacity and a retention window that survives weekend incidents.",
  "Platform Engineer", "the clickstream Kinesis stream with 2 shards and 48-hour retention",
  "personalization consumes real-time events and weekend replays are possible",
  ["Stream `acme-clickstream` ACTIVE with exactly 2 shards (PROVISIONED mode).",
   "Retention period 48 hours.",
   "Tagged domain=personalization.",
   "Module pushed (outputs: stream arn)."],
  '''resource "aws_kinesis_stream" "clicks" {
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
''',
  [aws_probe("stream-shards", "aws kinesis describe-stream-summary --stream-name acme-clickstream --output json | grep -q '\"OpenShardCount\": 2'"),
   aws_probe("stream-retention", "aws kinesis describe-stream-summary --stream-name acme-clickstream --output json | grep -q '\"RetentionPeriodHours\": 48'"),
   repo_probe("streaming-infra", r'retention_period\s*=\s*48', "streaming-code-in-repo")],
  ["shard_count only applies in PROVISIONED mode — say so explicitly.",
   "Retention is HOURS here (24-8760). 48 = weekend-proof.",
   "describe-stream-summary is the cheap verification call."], 3058))

# 059 — dynamodb GSI + TTL
S.append(story("059-ddb-sessions", "INFRA-418", "sessions-infra",
  "Provision the sessions table with GSI and TTL",
  "INFRA-418: DynamoDB sessions table — user_id GSI, expires_at TTL, on-demand billing",
  "Sessions need lookup by session AND by user, and they must expire themselves.",
  "Platform Engineer", "the acme-sessions DynamoDB table with a by_user GSI and TTL on expires_at",
  "session lookups scale both ways and stale sessions clean themselves up",
  ["Table `acme-sessions` exists, PAY_PER_REQUEST, hash key session_id (S).",
   "GSI `by_user` on user_id (S), ALL projection.",
   "TTL ENABLED on attribute expires_at.",
   "Module pushed (outputs: table name)."],
  '''resource "aws_dynamodb_table" "sessions" {
  name         = "acme-sessions"
  billing_mode = "PAY_PER_REQUEST"
  hash_key     = "session_id"

  attribute {
    name = "session_id"
    type = "S"
  }

  attribute {
    name = "user_id"
    type = "S"
  }

  global_secondary_index {
    name            = "by_user"
    hash_key        = "user_id"
    projection_type = "ALL"
  }

  ttl {
    attribute_name = "expires_at"
    enabled        = true
  }
}

output "table" {
  value = aws_dynamodb_table.sessions.name
}
''',
  [aws_probe("table-gsi", "aws dynamodb describe-table --table-name acme-sessions --output json | grep -q by_user"),
   aws_probe("table-ttl", "aws dynamodb describe-time-to-live --table-name acme-sessions --output json | grep -q ENABLED"),
   repo_probe("sessions-infra", r'global_secondary_index[\s\S]*ttl', "sessions-code-in-repo")],
  ["Every key used by the table OR its GSIs needs an attribute block — and nothing else does.",
   "TTL is enabled per-attribute; the attribute holds epoch seconds.",
   "describe-table for the GSI, describe-time-to-live for TTL — two calls, two criteria."], 3059))

# 060 — S3 event notification → SQS
S.append(story("060-s3-events", "INFRA-419", "ingest-infra",
  "Wire upload notifications: S3 events into the ingest queue",
  "INFRA-419: S3 → SQS event notification for acme-uploads (ObjectCreated, prefix incoming/)",
  "When a file lands, a message must follow. Bucket, queue, policy, notification — the full ingestion handshake.",
  "Platform Engineer", "ObjectCreated events from the uploads bucket delivered to the ingest queue",
  "the ingest pipeline reacts to uploads in seconds without polling the bucket",
  ["Bucket `acme-uploads` and queue `acme-ingest` exist.",
   "Queue policy allows S3 (the bucket) to SendMessage.",
   "Bucket notification: s3:ObjectCreated:* → the queue, filtered to prefix incoming/.",
   "Module pushed (outputs: bucket, queue url)."],
  '''resource "aws_s3_bucket" "uploads" {
  bucket = "acme-uploads"
}

resource "aws_sqs_queue" "ingest" {
  name = "acme-ingest"
}

resource "aws_sqs_queue_policy" "allow_s3" {
  queue_url = aws_sqs_queue.ingest.url

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = { Service = "s3.amazonaws.com" }
      Action    = "sqs:SendMessage"
      Resource  = aws_sqs_queue.ingest.arn
      Condition = { ArnLike = { "aws:SourceArn" = aws_s3_bucket.uploads.arn } }
    }]
  })
}

resource "aws_s3_bucket_notification" "uploads" {
  bucket = aws_s3_bucket.uploads.id

  queue {
    queue_arn     = aws_sqs_queue.ingest.arn
    events        = ["s3:ObjectCreated:*"]
    filter_prefix = "incoming/"
  }

  depends_on = [aws_sqs_queue_policy.allow_s3]
}

output "bucket" {
  value = aws_s3_bucket.uploads.bucket
}

output "queue_url" {
  value = aws_sqs_queue.ingest.url
}
''',
  [aws_probe("notification-wired", "aws s3api get-bucket-notification-configuration --bucket acme-uploads --output json | grep -q QueueArn"),
   aws_probe("event-flows", "echo test-payload > /tmp/e2e.txt && aws s3 cp /tmp/e2e.txt s3://acme-uploads/incoming/e2e.txt >/dev/null && sleep 3 && aws sqs receive-message --queue-url $(aws sqs get-queue-url --queue-name acme-ingest --output text) --wait-time-seconds 5 --output json | grep -q e2e.txt"),
   repo_probe("ingest-infra", r'aws_s3_bucket_notification', "ingest-code-in-repo")],
  ["Order matters: the queue POLICY must exist before the bucket notification validates.",
   "The notification's queue block wants the ARN; the policy allows the s3 service principal.",
   "The best verification is END TO END: upload a file, receive the message. Do it.",
   "depends_on makes the ordering explicit instead of lucky."], 3060, level="senior", minutes=50,
  labels=["terraform","aws","s3","sqs","event-driven"]))

for sc in S:
    emit(sc)
print("part 4 (INFRA):", len(S))
