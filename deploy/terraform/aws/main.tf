# A Vole instance on EC2, configured by cloud-init.
#
# Run it from a clone of the Vole repository, because the machine's user data is
# deploy/cloud-init/vole.yaml and is read by its path:
#
#   cd deploy/terraform/aws
#   terraform init
#   terraform apply \
#     -var region=eu-central-1 \
#     -var domain=forge.example.com \
#     -var "admin_ssh_public_key=$(cat ~/.ssh/id_ed25519.pub)" \
#     -var vole_package_url=https://example.com/r/vole/releases/v0.2.0/artifacts/vole_0.2.0-1_amd64.deb
#
# Credentials come from the usual AWS environment or profile. See
# docs/deploy/aws.md.

terraform {
  required_version = ">= 1.9"
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = ">= 5.60"
    }
  }
}

provider "aws" {
  region = var.region
}

# Ubuntu's own images, published by Canonical. The filter names the release and
# architecture rather than an AMI id, so the plan picks the current image in
# whatever region is chosen.
data "aws_ami" "ubuntu" {
  most_recent = true
  owners      = ["099720109477"]

  filter {
    name   = "name"
    values = ["ubuntu/images/hvm-ssd-gp3/ubuntu-noble-24.04-amd64-server-*"]
  }

  filter {
    name   = "virtualization-type"
    values = ["hvm"]
  }
}

locals {
  tags = {
    Name = var.name
    app  = "vole"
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

resource "aws_key_pair" "admin" {
  key_name   = "${var.name}-admin"
  public_key = trimspace(var.admin_ssh_public_key)
  tags       = local.tags
}

resource "aws_security_group" "vole" {
  name        = var.name
  description = "Vole software forge"
  tags        = local.tags

  ingress {
    description = "Server login"
    from_port   = 22
    to_port     = 22
    protocol    = "tcp"
    cidr_blocks = var.ssh_admin_cidrs
  }

  # Git over SSH. Restricting this to your team's addresses is the cheapest way
  # to take the write surface off the internet.
  ingress {
    description = "Git over SSH"
    from_port   = 2222
    to_port     = 2222
    protocol    = "tcp"
    cidr_blocks = var.ssh_admin_cidrs
  }

  ingress {
    description = "HTTP, used for the certificate challenge"
    from_port   = 80
    to_port     = 80
    protocol    = "tcp"
    cidr_blocks = ["0.0.0.0/0"]
  }

  ingress {
    description = "HTTPS"
    from_port   = 443
    to_port     = 443
    protocol    = "tcp"
    cidr_blocks = ["0.0.0.0/0"]
  }

  ingress {
    description = "ICMP"
    from_port   = -1
    to_port     = -1
    protocol    = "icmp"
    cidr_blocks = ["0.0.0.0/0"]
  }

  egress {
    from_port   = 0
    to_port     = 0
    protocol    = "-1"
    cidr_blocks = ["0.0.0.0/0"]
  }
}

resource "aws_instance" "vole" {
  ami                         = data.aws_ami.ubuntu.id
  instance_type               = var.instance_type
  key_name                    = aws_key_pair.admin.key_name
  vpc_security_group_ids      = [aws_security_group.vole.id]
  associate_public_ip_address = true
  user_data                   = local.user_data
  tags                        = local.tags

  # The instance is the only copy of its accounts, CI history, and the host key
  # people's clients pin. Deleting it has to be done on purpose, from outside
  # Terraform, or by lifting the protection.
  disable_api_termination = var.protect_instance

  root_block_device {
    volume_size = var.disk_gb
    volume_type = "gp3"
    encrypted   = true
    tags        = local.tags
  }

  metadata_options {
    http_endpoint = "enabled"
    http_tokens   = "required"
  }

  lifecycle {
    # user_data only matters at first boot; changing it later would replace the
    # machine, and the machine is the instance's data.
    ignore_changes = [user_data]
  }
}

# A fixed address. An EC2 public address changes when the instance is stopped and
# started, and clients pin both the host name and Vole's SSH host key.
resource "aws_eip" "vole" {
  domain = "vpc"
  tags   = local.tags
}

resource "aws_eip_association" "vole" {
  instance_id   = aws_instance.vole.id
  allocation_id = aws_eip.vole.id
}

data "aws_route53_zone" "this" {
  count = var.create_dns ? 1 : 0

  name         = var.dns_zone
  private_zone = false
}

resource "aws_route53_record" "forge" {
  count = var.create_dns ? 1 : 0

  zone_id = data.aws_route53_zone.this[0].zone_id
  name    = var.domain
  type    = "A"
  ttl     = 300
  records = [aws_eip.vole.public_ip]
}

resource "aws_security_group" "runner" {
  count = var.runner ? 1 : 0

  name        = "${var.name}-runner"
  description = "Vole CI runner"
  tags        = local.tags

  # Nothing arrives except the operator's own shell. The runner dials out to the
  # instance and to the registries its images come from.
  ingress {
    description = "Server login"
    from_port   = 22
    to_port     = 22
    protocol    = "tcp"
    cidr_blocks = var.ssh_admin_cidrs
  }

  ingress {
    description = "ICMP"
    from_port   = -1
    to_port     = -1
    protocol    = "icmp"
    cidr_blocks = ["0.0.0.0/0"]
  }

  egress {
    from_port   = 0
    to_port     = 0
    protocol    = "-1"
    cidr_blocks = ["0.0.0.0/0"]
  }
}

resource "aws_instance" "runner" {
  count = var.runner ? 1 : 0

  ami                         = data.aws_ami.ubuntu.id
  instance_type               = var.runner_type
  key_name                    = aws_key_pair.admin.key_name
  vpc_security_group_ids      = [aws_security_group.runner[0].id]
  associate_public_ip_address = true
  user_data                   = local.runner_user_data
  tags                        = local.tags

  # A runner holds no data worth protecting from a rebuild: its checkouts and
  # caches are copies of what the repositories have.
  disable_api_termination = false

  root_block_device {
    volume_size = var.runner_disk_gb
    volume_type = "gp3"
    encrypted   = true
    tags        = local.tags
  }

  metadata_options {
    http_endpoint = "enabled"
    http_tokens   = "required"
  }

  lifecycle {
    ignore_changes = [user_data]
  }
}
