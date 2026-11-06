# Vole on AWS

This creates one EC2 instance, a security group, a key pair, and an elastic
address, then turns the machine into a Vole instance on first boot. It takes
about three minutes.

## What you need

- Credentials for an account that may create instances, security groups, and
  elastic addresses. The usual AWS environment variables or profile are enough;
  no permission is needed for anything outside the instance and its address
  unless DNS is also managed here.
- A DNS name, such as `forge.example.com`. Either point it at the elastic address,
  or let Terraform create the record if the name is in a Route 53 zone this
  account holds.
- Your SSH public key, and the URL of a Vole `.deb` for `amd64`.

## Deploy

From a clone of the Vole repository:

```sh
export AWS_PROFILE=...             # or AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY
cd deploy/terraform/aws
terraform init

terraform apply \
  -var region=eu-central-1 \
  -var domain=forge.example.com \
  -var "admin_ssh_public_key=$(cat ~/.ssh/id_ed25519.pub)" \
  -var vole_package_url=https://example.com/r/vole/releases/v0.2.0/artifacts/vole_0.2.0-1_amd64.deb
```

Type `yes` when it asks. Then point `forge.example.com` at the `public_ipv4`
output, or pass `-var create_dns=true -var dns_zone=example.com` to have Terraform
create the record in Route 53.

## What you get

```text
web_url       = "https://forge.example.com"
git_remote    = "ssh://git@forge.example.com:2222/"
public_ipv4   = "203.0.113.10"
admin_account = "admin"
server_login  = "ssh -i <private-key> ubuntu@203.0.113.10"
```

Open `web_url` after DNS resolves. The account named by `admin_account` is an
instance admin and has no passkey yet; issue one from your laptop:

```sh
vole admin --remote ssh://git@forge.example.com:2222 account invite admin
```

## The settings worth changing

Everything else has a working default. Pass these with `-var` or in a
`terraform.tfvars` file beside `main.tf`.

| Setting | Default | What it does |
|---|---|---|
| `ssh_admin_cidrs` | everything | Addresses that may reach port 22 (server login) and 2222 (Git over SSH). Setting this to your team's range is the cheapest way to keep the write side private. This is the one setting to change before you leave a public instance running |
| `instance_type` | `t3.medium` | 2 vCPU, 4 GB. `t3.large` doubles the memory if builds run on this machine |
| `disk_gb` | `40` | Root volume. Repositories, LFS objects, CI logs, and build artifacts live on it; grow it before it fills |
| `region` | `eu-central-1` | Any region with an Ubuntu 24.04 `amd64` image, which is all of them |
| `name` | `vole` | Name of the instance, key pair, and security group |
| `tls_mode` | `acme` | `proxy` leaves TLS to a proxy you run instead, and serves plain HTTP on loopback |
| `instance_name` | `Vole` | What the landing page calls this forge |
| `runner` | `false` | Create a second machine that runs CI jobs. See [CI runners](runner.md): it needs one more step per repository before it takes work |
| `runner_type` | `t3.medium` | Instance type for that machine. Builds want memory, so raise this before the forge's own type |
| `runner_disk_gb` | `40` | Its root volume. Container images and caches fill this, not the repositories |
| `runner_labels` | `["linux"]` | What the runner advertises; a job with `runs-on` only comes to a machine carrying every label it asks for |
| `runner_network` | `bridge` | Whether a job that asks for a network gets one. Jobs that fetch dependencies need it |
| `protect_instance` | `true` | Refuses termination through the API, so `terraform destroy` needs `-var protect_instance=false` |

`terraform apply` is safe to run again: it reports no changes. It does not upgrade
Vole, and it does not touch the machine's data.

With `-var runner=true`, `terraform output runner_setup` prints the commands that
let the second machine take jobs. It needs one step per repository before it
receives any work; see [CI runners](runner.md).

The elastic address is not decoration. An EC2 public address changes when an
instance is stopped and started, and both the host name in `public_url` and the
SSH host key people's Git clients pin depend on the instance keeping its
address.

## If something is not right

- **The browser shows a certificate warning.** DNS is not answering with the
  elastic address yet, or ports 80 and 443 are not reachable. Check with
  `dig +short forge.example.com`, then look at `journalctl -u vole | grep -i acme`
  on the machine.
- **Ports 80 and 443 time out.** The default VPC's subnet needs a route to an
  internet gateway. Terraform does not create a VPC; it uses the account's
  default one.
- **The instance is up but the forge is not.** First-boot output is in
  `/var/log/vole-first-boot.log`, and the service log is `journalctl -u vole`
  through Systems Manager or the EC2 console. The usual cause is a package URL
  that 404s or is for the other architecture.
- **`terraform apply` fails on credentials.** No profile or keys were found, or
  the identity may not create instances.
- **Pushing is refused.** Port 2222 has to be reachable from where you push, and
  the key has to belong to an account. `vole whoami --remote
  ssh://git@forge.example.com:2222` says which account your key is.

## Next

- [Deploying Vole](README.md) — backups, upgrades, and what first boot does
- [Packages](../packaging.md) — the `.deb`, the unit file, and upgrades on the machine
- [Accounts and access](../accounts-and-access.md) — the first accounts, roles, and passkeys
