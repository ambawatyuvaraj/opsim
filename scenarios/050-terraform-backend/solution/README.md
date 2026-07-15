# Solution (author-only)

Acceptance path: copy main.tf into a clone of the seeded repo, run
`terraform init && terraform apply -auto-approve` FROM THE JUMP BOX (the
sandbox endpoint env lives there), commit + push, and the probes verify:
- real S3 bucket acme-tf-state exists with versioning Enabled (aws CLI)
- real DynamoDB table acme-tf-locks exists with LockID hash key
- main.tf at repo HEAD defines both resources + versioning
