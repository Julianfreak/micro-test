output "application_url" {
  description = "HTTPS URL for the application."
  value       = "https://${aws_cloudfront_distribution.main.domain_name}"
}

output "google_redirect_url" {
  description = "Register this exact URL as a Google OAuth authorized redirect URI."
  value       = "https://${aws_cloudfront_distribution.main.domain_name}/auth/google/callback"
}

output "api_ecr_repository_url" {
  description = "ECR repository for the Go API image."
  value       = aws_ecr_repository.api.repository_url
}

output "web_ecr_repository_url" {
  description = "ECR repository for the frontend image."
  value       = aws_ecr_repository.web.repository_url
}

output "database_endpoint" {
  description = "Private RDS endpoint, reachable only from the API tasks."
  value       = aws_db_instance.main.address
}

output "database_name" {
  description = "Initial PostgreSQL database name."
  value       = aws_db_instance.main.db_name
}

output "database_username" {
  description = "RDS master username."
  value       = aws_db_instance.main.username
}

output "database_master_secret_arn" {
  description = "Secrets Manager ARN containing the RDS-managed master credentials."
  value       = aws_db_instance.main.master_user_secret[0].secret_arn
}

output "application_secret_arns" {
  description = "Secrets Manager ARNs to populate before starting the API."
  value       = { for key, secret in aws_secretsmanager_secret.application : key => secret.arn }
}

output "ecs_cluster_name" {
  description = "ECS cluster name."
  value       = aws_ecs_cluster.main.name
}
