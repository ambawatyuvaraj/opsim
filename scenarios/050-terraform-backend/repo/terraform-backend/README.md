# terraform-backend

Terraform remote-state backend infrastructure for Acme Retail (INFRA-402).

## The sandbox
This workspace talks to Acme's cloud sandbox — a real AWS-compatible endpoint.
The environment is already configured in your shell:

    AWS_ENDPOINT_URL   points at the sandbox
    AWS_*              synthetic credentials (region us-east-1)

`provider.tf` is pre-wired to use it. `terraform init/plan/apply` and the
`aws` CLI both work exactly as they would against AWS.

## Your task (see the INFRA-402 ticket)
Write `main.tf` provisioning the state backend: a versioned S3 bucket
`acme-tf-state` and a DynamoDB lock table `acme-tf-locks` (hash key `LockID`).
Then `terraform apply`, verify with the aws CLI, and push your code.
