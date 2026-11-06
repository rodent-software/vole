variable "name" {
  description = "Name for the instance, key pair, and security group."
  type        = string
  default     = "vole"
}

variable "domain" {
  description = "DNS name the instance answers on, as in forge.example.com. It becomes public_url, and passkeys are bound to it, so it cannot change later without re-enrolling everyone."
  type        = string

  validation {
    condition     = !startswith(var.domain, "http://") && !startswith(var.domain, "https://")
    error_message = "domain is a bare host name: forge.example.com, not https://forge.example.com."
  }
}

variable "admin_account" {
  description = "Name of the first account, made an instance admin. Account names are permanent."
  type        = string
  default     = "admin"
}

variable "admin_ssh_public_key" {
  description = "Public key of the first account, as in file contents: ssh-ed25519 AAAAC3... you@host."
  type        = string
}

variable "admin_email" {
  description = "Contact address given to the certificate authority. Optional but recommended when ACME is on."
  type        = string
  default     = ""
}

variable "instance_name" {
  description = "Name the landing page shows."
  type        = string
  default     = "Vole"
}

variable "tls_mode" {
  description = "acme lets Vole obtain its own certificate on ports 80 and 443 and needs DNS pointing here. proxy leaves TLS to a proxy in front and serves plain HTTP on loopback."
  type        = string
  default     = "acme"

  validation {
    condition     = contains(["acme", "proxy"], var.tls_mode)
    error_message = "tls_mode must be acme or proxy."
  }
}

variable "vole_package_url" {
  description = "URL of the .deb for this machine's architecture, from a Vole release page: https://.../r/vole/releases/v0.2.0/artifacts/vole_0.2.0-1_amd64.deb"
  type        = string
}

variable "protect_instance" {
  description = "Refuse to terminate the instance from the API while true. A machine holding a team's repositories should not disappear because of a mistyped command."
  type        = bool
  default     = true
}

variable "region" {
  description = "AWS region, as in eu-central-1 or us-east-1."
  type        = string
  default     = "eu-central-1"
}

variable "instance_type" {
  description = "EC2 instance type. t3.medium (2 vCPU, 4 GB) is enough for a small team. Graviton types need an arm64 image and an arm64 package."
  type        = string
  default     = "t3.medium"
}

variable "disk_gb" {
  description = "Root volume size in GiB. Repositories, LFS objects, and CI logs live on it; 40 is a reasonable start."
  type        = number
  default     = 40
}

variable "create_dns" {
  description = "Create the A record in a Route 53 hosted zone this account already holds. Leave false to point your own DNS at the address output instead."
  type        = bool
  default     = false
}

variable "dns_zone" {
  description = "Hosted zone name for create_dns, as in example.com. Must match the zone exactly."
  type        = string
  default     = ""
}

variable "ssh_admin_cidrs" {
  description = "Addresses allowed to reach port 22 (server login) and port 2222 (Git over SSH). Restrict these to your team if you can."
  type        = list(string)
  default     = ["0.0.0.0/0"]
}

variable "cloud_init_file" {
  description = "Override the user data file. Empty uses deploy/cloud-init/vole.yaml from this repository."
  type        = string
  default     = ""
}
