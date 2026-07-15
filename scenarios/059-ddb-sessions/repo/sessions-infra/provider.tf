terraform {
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
