variable "name" {
  description = "Name for the server, firewall, and SSH key. Server names are unique per Hetzner project."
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
  description = "Refuse to delete or rebuild the server from the API while true. A machine holding a team's repositories should not disappear because of a mistyped command."
  type        = bool
  default     = true
}

variable "location" {
  description = "Hetzner location, as in fsn1 (Falkenstein), nbg1 (Nuremberg), hel1 (Helsinki), ash (Ashburn), hil (Hillsboro), sin (Singapore)."
  type        = string
  default     = "fsn1"
}

variable "server_type" {
  description = "Hetzner server type. cx22 (2 vCPU, 4 GB, 40 GB) is enough for a small team; cx32 doubles the CPU and disk."
  type        = string
  default     = "cx22"
}

variable "image" {
  description = "Ubuntu or Debian image name. The cloud-init file runs on either."
  type        = string
  default     = "ubuntu-24.04"
}

variable "enable_backups" {
  description = "Daily Hetzner snapshots, kept for a week. Costs about 20% of the server price, and is not a substitute for an off-site copy of the instance."
  type        = bool
  default     = true
}

variable "create_dns" {
  description = "Create the A record in a Hetzner DNS zone this project already owns. Leave false to point your own DNS at the address output instead."
  type        = bool
  default     = false
}

variable "dns_zone" {
  description = "Zone for create_dns, as in example.com. The record is created for the domain variable."
  type        = string
  default     = ""
}

variable "ssh_admin_cidrs" {
  description = "Addresses allowed to reach port 22 (server login) and port 2222 (Git over SSH). Restrict these to your team if you can."
  type        = list(string)
  default     = ["0.0.0.0/0", "::/0"]
}

variable "cloud_init_file" {
  description = "Override the user data file. Empty uses deploy/cloud-init/vole.yaml from this repository."
  type        = string
  default     = ""
}

variable "runner" {
  description = "Create a second machine that runs CI jobs. See docs/deploy/runner.md: an admin has to register its key and allow it on a repository before it receives any work."
  type        = bool
  default     = false
}

variable "runner_type" {
  description = "Server type for the runner. Builds want memory, so this is worth raising before the instance's own type."
  type        = string
  default     = "cx22"
}

variable "runner_labels" {
  description = "Labels this runner advertises, which a job's runs-on asks for."
  type        = list(string)
  default     = ["linux"]
}

variable "runner_network" {
  description = "none gives a job no network even if it asks; bridge gives one to a job that asks. Jobs that fetch dependencies need bridge."
  type        = string
  default     = "bridge"

  validation {
    condition     = contains(["none", "bridge"], var.runner_network)
    error_message = "runner_network must be none or bridge."
  }
}

variable "runner_cloud_init_file" {
  description = "Override the runner's user data file. Empty uses deploy/cloud-init/runner.yaml from this repository."
  type        = string
  default     = ""
}
