# A Vole instance on DigitalOcean, configured by cloud-init.
#
# Run it from a clone of the Vole repository, because the machine's user data is
# deploy/cloud-init/vole.yaml and is read by its path:
#
#   cd deploy/terraform/digitalocean
#   terraform init
#   terraform apply \
#     -var domain=forge.example.com \
#     -var "admin_ssh_public_key=$(cat ~/.ssh/id_ed25519.pub)" \
#     -var vole_package_url=https://example.com/r/vole/releases/v0.2.0/artifacts/vole_0.2.0-1_amd64.deb
#
# DIGITALOCEAN_TOKEN must be set. See docs/deploy/digitalocean.md.

terraform {
  required_version = ">= 1.9"
  required_providers {
    digitalocean = {
      source  = "digitalocean/digitalocean"
      version = ">= 2.40"
    }
  }
}

provider "digitalocean" {}

locals {
  labels = ["app:vole"]

  user_data = templatefile(
    var.cloud_init_file != "" ? var.cloud_init_file : "${path.module}/../../cloud-init/vole.yaml",
    {
      hostname         = var.domain
      admin_account    = var.admin_account
      admin_ssh_key    = trimspace(var.admin_ssh_public_key)
      admin_email      = var.admin_email
      instance_name    = var.instance_name
      tls_mode         = var.tls_mode
      vole_package_url = var.vole_package_url
    }
  )

  # A runner is a second machine with its own job: it leases work from the
  # instance, runs each job in a container, and reports the result. It does not
  # need a name of its own, an address that stays put, or backups.
  runner_user_data = templatefile(
    var.runner_cloud_init_file != "" ? var.runner_cloud_init_file : "${path.module}/../../cloud-init/runner.yaml",
    {
      runner_hostname  = "${var.name}-runner"
      forge_host       = var.domain
      runner_runtime   = "podman"
      runner_network   = var.runner_network
      runner_dir       = "/var/lib/vole-runner"
      runner_labels    = join(" ", [for label in var.runner_labels : "--label ${label}"])
      vole_package_url = var.vole_package_url
    }
  )
}

resource "digitalocean_ssh_key" "admin" {
  name       = "${var.name}-admin"
  public_key = trimspace(var.admin_ssh_public_key)
}

resource "digitalocean_firewall" "vole" {
  name        = var.name
  droplet_ids = [digitalocean_droplet.vole.id]

  inbound_rule {
    protocol         = "tcp"
    port_range       = "22"
    source_addresses = var.ssh_admin_cidrs
  }

  # Git over SSH. Restricting this to your team's addresses is the cheapest way
  # to take the write surface off the internet.
  inbound_rule {
    protocol         = "tcp"
    port_range       = "2222"
    source_addresses = var.ssh_admin_cidrs
  }

  inbound_rule {
    protocol         = "tcp"
    port_range       = "80"
    source_addresses = ["0.0.0.0/0", "::/0"]
  }

  inbound_rule {
    protocol         = "tcp"
    port_range       = "443"
    source_addresses = ["0.0.0.0/0", "::/0"]
  }

  inbound_rule {
    protocol         = "icmp"
    source_addresses = ["0.0.0.0/0", "::/0"]
  }

  outbound_rule {
    protocol              = "tcp"
    port_range            = "1-65535"
    destination_addresses = ["0.0.0.0/0", "::/0"]
  }

  outbound_rule {
    protocol              = "udp"
    port_range            = "1-65535"
    destination_addresses = ["0.0.0.0/0", "::/0"]
  }

  outbound_rule {
    protocol              = "icmp"
    destination_addresses = ["0.0.0.0/0", "::/0"]
  }
}

resource "digitalocean_droplet" "vole" {
  name     = var.name
  image    = var.image
  size     = var.size
  region   = var.region
  ssh_keys = [digitalocean_ssh_key.admin.fingerprint]
  tags     = local.labels
  ipv6     = true

  user_data = local.user_data

  # Free: the agent reports CPU and disk to DigitalOcean's graphs, which is the
  # quickest way to see that a build ate the disk.
  monitoring = true

  # Weekly droplet backups. Not a substitute for a copy you keep elsewhere; see
  # docs/deploy/README.md.
  backups = var.enable_backups

  lifecycle {
    ignore_changes = [user_data]
  }
}

resource "digitalocean_domain" "this" {
  count = var.create_dns ? 1 : 0

  name = var.dns_zone
}

resource "digitalocean_record" "forge" {
  count = var.create_dns ? 1 : 0

  domain = digitalocean_domain.this[0].name
  type   = "A"
  name   = "@"
  value  = digitalocean_droplet.vole.ipv4_address
  ttl    = 300
}

resource "digitalocean_firewall" "runner" {
  count = var.runner ? 1 : 0

  name        = "${var.name}-runner"
  droplet_ids = [digitalocean_droplet.runner[0].id]

  # Nothing arrives except the operator's own shell. The runner dials out to the
  # instance and to the registries its images come from.
  inbound_rule {
    protocol         = "tcp"
    port_range       = "22"
    source_addresses = var.ssh_admin_cidrs
  }

  inbound_rule {
    protocol         = "icmp"
    source_addresses = ["0.0.0.0/0", "::/0"]
  }

  outbound_rule {
    protocol              = "tcp"
    port_range            = "1-65535"
    destination_addresses = ["0.0.0.0/0", "::/0"]
  }

  outbound_rule {
    protocol              = "udp"
    port_range            = "1-65535"
    destination_addresses = ["0.0.0.0/0", "::/0"]
  }

  outbound_rule {
    protocol              = "icmp"
    destination_addresses = ["0.0.0.0/0", "::/0"]
  }
}

resource "digitalocean_droplet" "runner" {
  count = var.runner ? 1 : 0

  name     = "${var.name}-runner"
  image    = var.image
  size     = var.runner_type
  region   = var.region
  ssh_keys = [digitalocean_ssh_key.admin.fingerprint]
  tags     = local.labels
  ipv6     = true

  user_data = local.runner_user_data

  monitoring = true

  # A runner holds no data worth a backup: its checkouts and caches are copies of
  # what the repositories have.
  backups = false

  lifecycle {
    ignore_changes = [user_data]
  }
}
