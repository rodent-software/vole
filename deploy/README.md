# Deployment files

The files here put a Vole instance on a fresh machine. The platform guides
start with [Deploy on Linux](../docs/deploy/linux.md); this page is what is in
the box.

| Path | What it is |
|---|---|
| `cloud-init/vole.yaml` | The forge's first-boot file. Installs the package, writes the configuration, creates the instance admin, starts the service |
| `cloud-init/runner.yaml` | The CI runner's first-boot file. Paca and its guest assets, an unprivileged account in `kvm`, a pinned host key, and the unit enabled |
| `cloud-init/render.sh` | Fills either file in from the environment, for pasting into a provider's user-data field |
| `docker/Dockerfile` | The server image definition. Build it from the repository root with `docker build -f deploy/docker/Dockerfile .`; the GitHub mirror publishes it as `ghcr.io/rodent-software/vole` (`latest` follows `main`, while `vX.Y.Z` and `X.Y.Z` are release tags). See [Deploy in Docker](../docs/deploy/docker.md) |
| `docker/vole.toml` | The configuration the image starts with |
| `docker/entrypoint.sh` | Runs `vole admin init` once, then the command you asked for |

Cloud-init is the deployment story for a machine you run yourself. A Vole
instance is one package, one configuration file, and one directory on local disk,
so a first-boot file that installs the package and writes the configuration is
everything that happens *inside* the machine. What a provider configuration would
do outside it — a firewall, an address, a DNS record — is three fields in a
console the operator already has open. The image under `docker/` is the same
single process and one data directory for hosts that deploy containers; it is
not a CI runner image, because a runner needs a hypervisor and Paca's guest
assets of its own.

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
  package install. See [Deploy on Linux](../docs/deploy/linux.md#what-the-package-installs).


The runner's unit and its configuration example ship in the package, not here:
`packaging/systemd/vole-runner.service` and `packaging/runner.env`. One binary is
the forge, the runner, the CLI, and the library, so one package carries both
units.

`scripts/check-deploy.py` and the `deployment files` step in
`.vole/workflows/verify.yaml` check these files on every push: the YAML parses,
each template renders with no placeholder left behind, the boot and container
scripts are valid `sh`, every Dockerfile `COPY` source exists in the build
context, and the runner's template, unit, and packaged example agree. It needs no
container runtime, cloud credentials, or network.
