# Deployment files

The files here put a Vole instance on a fresh machine. The guides are in
[docs/deploy](../docs/deploy/README.md); this page is what is in the box.

| Path | What it is |
|---|---|
| `cloud-init/vole.yaml` | The first-boot file. Installs the package, writes the configuration, creates the instance admin, starts the service. Used by every path below |
| `cloud-init/render.sh` | Renders that file for a machine you create by hand, with no Terraform |
| `terraform/hetzner`, `terraform/digitalocean`, `terraform/aws` | One complete Terraform configuration per cloud: machine, firewall, address, and optional DNS record. Each is used as a root module |
| `docker/Dockerfile` | The server in one image, built from this repository |
| `docker/compose.yaml` | That image, with a volume for the instance and a health check |
| `docker/vole.toml` | The configuration the image starts with, and the file to copy for a deployment |
| `docker/entrypoint.sh` | Runs `vole admin init` once, then the command you asked for |

Two things are deliberate:

- **The cloud-init file is the single source of truth.** The Terraform
  configurations render it with `templatefile()`; `render.sh` renders it with
  `envsubst`. Neither has its own copy of the setup steps, so a fix lands
  everywhere at once.
- **There are no machine images.** A golden image per cloud would need a
  publishing pipeline and a per-cloud import, and it would go stale between
  releases. Installing a `.deb` during first boot takes about thirty seconds and
  always installs the version you named.

Nothing here configures a machine after that first boot. Upgrades are a package
install on the machine, because a plan that replaces a server holding a team's
repositories is not a safe default. See [Packages](../docs/packaging.md).

`scripts/check-deploy.py` and the `deployment files` step in
`.vole/workflows/verify.yaml` check these files on every push: the YAML parses,
the template renders with no placeholder left behind, the boot script is valid
`sh`, and the Terraform is formatted.
