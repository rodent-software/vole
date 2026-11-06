# Deployment files

The files here put a Vole instance on a fresh machine. The guides are in
[docs/deploy](../docs/deploy/README.md); this page is what is in the box.

| Path | What it is |
|---|---|
| `cloud-init/vole.yaml` | The forge's first-boot file. Installs the package, writes the configuration, creates the instance admin, starts the service |
| `cloud-init/runner.yaml` | The CI runner's first-boot file. Rootless Podman, an unprivileged account, a pinned host key, and the unit enabled |
| `cloud-init/render.sh` | Fills either file in from the environment, for pasting into a provider's user-data field |
| `docker/Dockerfile` | The server in one image, built from this repository |
| `docker/compose.yaml` | That image, with a volume for the instance and a health check |
| `docker/vole.toml` | The configuration the image starts with, and the file to copy for a deployment |
| `docker/entrypoint.sh` | Runs `vole admin init` once, then the command you asked for |

Cloud-init is the whole deployment story, and it is deliberately the only one.
Vole is one package, one configuration file, and one directory, so a first-boot
file that installs the package and writes the configuration is the same work a
Terraform configuration would describe — without a provider, a state file, an API
token with write access to the account, or a second thing to keep upgraded. What
Terraform would do outside the machine — a firewall, an address, a DNS record —
is three fields in the console you already have open.

Three things are deliberate:

- **One first-boot file per role.** The two templates differ in what they install
  and which account they create, and nothing else. Neither has a copy of the
  other's setup steps.
- **No machine images.** A golden image per cloud would need a publishing pipeline
  and a per-cloud import, and it would go stale between releases. Installing a
  `.deb` during first boot takes about thirty seconds and always installs the
  version you named.
- **Nothing here runs twice.** First boot happens once; changing the instance
  afterwards is editing `/etc/vole/vole.toml` and restarting, and upgrading is a
  package install. See [Packages](../docs/packaging.md).

The runner's unit and its configuration example ship in the package, not here:
`packaging/systemd/vole-runner.service` and `packaging/runner.env`. One binary is
the forge, the runner, the CLI, and the library, so one package carries both
units.

`scripts/check-deploy.py` and the `deployment files` step in
`.vole/workflows/verify.yaml` check these files on every push: the YAML parses,
each template renders with no placeholder left behind, the boot scripts are valid
`sh`, the container files name paths that exist, and the runner's template, unit,
and packaged example agree. It needs no cloud credentials and no network.
