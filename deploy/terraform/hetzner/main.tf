# A Vole instance on Hetzner Cloud, configured by cloud-init.
#
# Run it from a clone of the Vole repository, because the machine's user data is
# deploy/cloud-init/vole.yaml and is read by its path:
#
#   cd deploy/terraform/hetzner
#   terraform init
#   terraform apply \
#     -var domain=forge.example.com \
#     -var "admin_ssh_public_key=$(cat ~/.ssh/id_ed25519.pub)" \
#     -var vole_package_url=https://example.com/r/vole/releases/v0.2.0/artifacts/vole_0.2.0-1_amd64.deb
#
# HCLOUD_TOKEN must be set. See docs/deploy/hetzner.md.

terraform {
  required_version = ">= 1.9"
  required_providers {
    hcloud = {
      source  = "hetznercloud/hcloud"
      version = ">= 1.49"
    }
  }
}

provider "hcloud" {}

locals {
  labels = {
    app = "vole"
  }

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
}

resource "hcloud_ssh_key" "admin" {
  name       = "${var.name}-admin"
  public_key = trimspace(var.admin_ssh_public_key)
  labels     = local.labels
}

resource "hcloud_firewall" "vole" {
  name   = var.name
  labels = local.labels

  rule {
    direction  = "in"
    protocol   = "icmp"
    source_ips = ["0.0.0.0/0", "::/0"]
  }

  # The provider's own SSH, used to log in and repair an instance. Git pushes do
  # not use it; they arrive on 2222 and are authenticated by Vole.
  rule {
    direction  = "in"
    protocol   = "tcp"
    port       = "22"
    source_ips = var.ssh_admin_cidrs
  }

  # Git over SSH. Allowing only your team's addresses here is the cheapest way to
  # take the write surface off the internet.
  rule {
    direction  = "in"
    protocol   = "tcp"
    port       = "2222"
    source_ips = var.ssh_admin_cidrs
  }

  rule {
    direction  = "in"
    protocol   = "tcp"
    port       = "80"
    source_ips = ["0.0.0.0/0", "::/0"]
  }

  rule {
    direction  = "in"
    protocol   = "tcp"
    port       = "443"
    source_ips = ["0.0.0.0/0", "::/0"]
  }
}

resource "hcloud_server" "vole" {
  name         = var.name
  image        = var.image
  server_type  = var.server_type
  location     = var.location
  ssh_keys     = [hcloud_ssh_key.admin.id]
  firewall_ids = [hcloud_firewall.vole.id]
  user_data    = local.user_data
  labels       = local.labels

  # The instance is the only copy of its accounts, CI history, and the host key
  # people's clients pin. Both protections have to be lifted on purpose.
  delete_protection  = var.protect_instance
  rebuild_protection = var.protect_instance

  # Daily snapshots, kept for a week by Hetzner. A backup you never restore is a
  # hope; see docs/deploy/README.md for why that is not the whole story.
  backups = var.enable_backups

  public_net {
    ipv4_enabled = true
    ipv6_enabled = true
  }

  lifecycle {
    # user_data only matters at first boot; changing it later would replace the
    # machine, and the machine is the instance's data.
    ignore_changes = [user_data]
  }
}

resource "hcloud_zone" "this" {
  count = var.create_dns ? 1 : 0

  name = var.dns_zone
  mode = "primary"
}

resource "hcloud_zone_rrset" "forge" {
  count = var.create_dns ? 1 : 0

  zone    = hcloud_zone.this[0].name
  name    = "@"
  type    = "A"
  records = [{ value = hcloud_server.vole.ipv4_address }]
}
