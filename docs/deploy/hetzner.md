# Vole on Hetzner Cloud

This creates one server, a firewall, and an SSH key, then turns the machine into
a Vole instance on first boot. It takes about three minutes and costs about the
price of a small server.

## What you need

- A Hetzner Cloud project and an API token for it, with read and write access.
  Put it in `HCLOUD_TOKEN`.
- A DNS name, such as `forge.example.com`. Either point it at the server address
  the plan prints, or let Terraform create the record if the domain's DNS is a
  zone in the same Hetzner project.
- Your SSH public key, and the URL of a Vole `.deb` for `amd64` (or `arm64` on a
  CAX server type).

## Deploy

From a clone of the Vole repository:

```sh
export HCLOUD_TOKEN=...            # your project token
cd deploy/terraform/hetzner
terraform init

terraform apply \
  -var domain=forge.example.com \
  -var "admin_ssh_public_key=$(cat ~/.ssh/id_ed25519.pub)" \
  -var vole_package_url=https://example.com/r/vole/releases/v0.2.0/artifacts/vole_0.2.0-1_amd64.deb
```

Type `yes` when it asks. Then, until DNS answers on the server's address, the
certificate cannot be issued; point `forge.example.com` at the `public_ipv4`
output (or pass `-var create_dns=true -var dns_zone=example.com` to have
Terraform do it).

## What you get

```text
web_url       = "https://forge.example.com"
git_remote    = "ssh://git@forge.example.com:2222/"
public_ipv4   = "203.0.113.10"
admin_account = "admin"
server_login  = "ssh root@203.0.113.10"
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
| `ssh_admin_cidrs` | everything | Addresses that may reach port 22 (server login) and 2222 (Git over SSH). Setting this to your team's range is the cheapest way to keep the write side private |
| `server_type` | `cx22` | 2 vCPU, 4 GB, 40 GB. `cx32` doubles the CPU and disk; `cax11` is the same size on arm64, and then the package URL must be the `arm64` one |
| `location` | `fsn1` | Falkenstein. `nbg1` Nuremberg, `hel1` Helsinki, `ash` Ashburn, `hil` Hillsboro, `sin` Singapore |
| `name` | `vole` | Name of the server, firewall, and SSH key in the project |
| `enable_backups` | `true` | Daily snapshots kept for a week, for about 20% of the server price |
| `tls_mode` | `acme` | `proxy` leaves TLS to a proxy you run instead, and serves plain HTTP on loopback |
| `instance_name` | `Vole` | What the landing page calls this forge |
| `runner` | `false` | Create a second machine that runs CI jobs. See [CI runners](runner.md): it needs one more step per repository before it takes work |
| `runner_type` | `cx22` | Server type for that machine. Builds want memory, so raise this before the forge's own type |
| `runner_labels` | `["linux"]` | What the runner advertises; a job with `runs-on` only comes to a machine carrying every label it asks for |
| `runner_network` | `bridge` | Whether a job that asks for a network gets one. Jobs that fetch dependencies need it |
| `protect_instance` | `true` | Refuses deletion and rebuild through the API, so `terraform destroy` needs `-var protect_instance=false` |

`terraform apply` is safe to run again: it reports no changes. It does not
upgrade Vole, and it does not touch the machine's data.

With `-var runner=true`, `terraform output runner_setup` prints the commands that
let the second machine take jobs. It needs one step per repository before it
receives any work; see [CI runners](runner.md).

## If something is not right

- **The browser shows a certificate warning.** DNS is not answering with the
  server's address yet, or ports 80 and 443 are not reachable. Check with
  `dig +short forge.example.com`, then look at `journalctl -u vole | grep -i acme`
  on the machine.
- **The machine is up but the forge is not.** First-boot output is in
  `/var/log/vole-first-boot.log`, and the service log is `journalctl -u vole`.
  The usual cause is a package URL that 404s or is for the other architecture.
- **`terraform apply` fails on credentials.** `HCLOUD_TOKEN` is unset or the token
  is read-only.
- **Pushing is refused.** Port 2222 has to be reachable from where you push, and
  the key has to belong to an account. `vole whoami --remote
  ssh://git@forge.example.com:2222` says which account your key is.

## Next

- [Deploying Vole](README.md) — backups, upgrades, and what first boot does
- [Packages](../packaging.md) — the `.deb`, the unit file, and upgrades on the machine
- [Accounts and access](../accounts-and-access.md) — the first accounts, roles, and passkeys
