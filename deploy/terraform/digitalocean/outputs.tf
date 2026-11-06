output "web_url" {
  description = "Where the instance answers, and what public_url is set to."
  value       = "https://${var.domain}"
}

output "git_remote" {
  description = "SSH address to clone from once a repository exists."
  value       = "ssh://git@${var.domain}:2222/"
}

output "public_ipv4" {
  description = "Point your own DNS at this if create_dns is false."
  value       = digitalocean_droplet.vole.ipv4_address
}

output "admin_account" {
  description = "The instance admin created at first boot. Sign in with the key you passed in."
  value       = var.admin_account
}

output "server_login" {
  description = "Shell access to the machine, for repairs and backups. Vole's own Git SSH is on 2222."
  value       = "ssh root@${digitalocean_droplet.vole.ipv4_address}"
}

output "dns_record" {
  description = "The record created when create_dns is true."
  value       = var.create_dns ? "${var.domain} A ${digitalocean_droplet.vole.ipv4_address}" : "not managed here; point ${var.domain} at ${digitalocean_droplet.vole.ipv4_address}"
}

output "runner_ipv4" {
  description = "The runner's address, or null when runner is false. Its only use is a shell."
  value       = var.runner ? digitalocean_droplet.runner[0].ipv4_address : null
}

output "runner_setup" {
  description = "The commands that let the runner take jobs. Run them from a machine that holds your admin key."
  value = var.runner ? join("\n", [
    "ssh root@${digitalocean_droplet.runner[0].ipv4_address} cat /var/lib/vole-runner/.ssh/id_ed25519.pub | vole admin --remote ssh://git@${var.domain}:2222 account create ci-runner-1 --bot --key -",
    "vole admin --remote ssh://git@${var.domain}:2222 acl runners add <repo> ci-runner-1",
    "vole admin --remote ssh://git@${var.domain}:2222 acl set-role <repo> ci-runner-1 read",
  ]) : "runner is false: pass -var runner=true to create one"
}
