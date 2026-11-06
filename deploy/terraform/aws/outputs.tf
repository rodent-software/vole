output "web_url" {
  description = "Where the instance answers, and what public_url is set to."
  value       = "https://${var.domain}"
}

output "git_remote" {
  description = "SSH address to clone from once a repository exists."
  value       = "ssh://git@${var.domain}:2222/"
}

output "public_ipv4" {
  description = "The elastic address. Point your own DNS at this if create_dns is false."
  value       = aws_eip.vole.public_ip
}

output "admin_account" {
  description = "The instance admin created at first boot. Sign in with the key you passed in."
  value       = var.admin_account
}

output "server_login" {
  description = "Shell access to the machine, for repairs and backups. Vole's own Git SSH is on 2222."
  value       = "ssh -i <private-key> ubuntu@${aws_eip.vole.public_ip}"
}

output "dns_record" {
  description = "The record created when create_dns is true."
  value       = var.create_dns ? "${var.domain} A ${aws_eip.vole.public_ip}" : "not managed here; point ${var.domain} at ${aws_eip.vole.public_ip}"
}
