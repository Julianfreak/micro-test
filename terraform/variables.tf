variable "aws_region" {
  description = "AWS region for the application resources."
  type        = string
  default     = "us-east-1"
}

variable "project_name" {
  description = "Prefix used to name AWS resources."
  type        = string
  default     = "micro-test"
}

variable "vpc_cidr" {
  description = "CIDR range for the application VPC."
  type        = string
  default     = "10.30.0.0/16"
}

variable "api_task_count" {
  description = "Number of API tasks. Keep at zero until secrets and images are ready."
  type        = number
  default     = 0

  validation {
    condition     = var.api_task_count >= 0
    error_message = "api_task_count must be zero or greater."
  }
}

variable "web_task_count" {
  description = "Number of frontend tasks. Keep at zero until images are ready."
  type        = number
  default     = 0

  validation {
    condition     = var.web_task_count >= 0
    error_message = "web_task_count must be zero or greater."
  }
}

variable "image_tag" {
  description = "Tag used for both ECR images."
  type        = string
  default     = "bootstrap"
}

variable "db_instance_class" {
  description = "RDS instance class for the development database."
  type        = string
  default     = "db.t4g.micro"
}

variable "db_name" {
  description = "Initial PostgreSQL database name."
  type        = string
  default     = "micro_test"
}

variable "db_username" {
  description = "RDS master username. RDS stores its generated password in Secrets Manager."
  type        = string
  default     = "micro_test_admin"
}

variable "api_cpu" {
  description = "Fargate CPU units for the API task."
  type        = number
  default     = 256
}

variable "api_memory" {
  description = "Fargate memory in MiB for the API task."
  type        = number
  default     = 512
}

variable "web_cpu" {
  description = "Fargate CPU units for the frontend task."
  type        = number
  default     = 256
}

variable "web_memory" {
  description = "Fargate memory in MiB for the frontend task."
  type        = number
  default     = 512
}
