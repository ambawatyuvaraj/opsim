# 050 — Terraform remote-state backend (INFRA story)

First IaC story: the user writes REAL Terraform and applies it against the
session's LocalStack cloud sandbox (a real AWS-compatible API, per-session
container). Verification runs the real aws CLI in the jump box — the bucket
and lock table must genuinely exist, versioning genuinely enabled, and the
code genuinely pushed. Teaches: provider/endpoint config, S3+DynamoDB state
backend pattern, verify-then-codify discipline.
