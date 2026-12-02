# Set up a CI runner

Run CI on a separate machine from the forge. A runner executes repository code
and can read every secret its jobs declare, so it should not share storage or
credentials with the account database and SSH host key.

You need a running Vole instance, an instance-admin SSH key, and an Ubuntu 24.04
or Debian 13 machine that can reach the instance's SSH port: 2222 with Vole's own
listener, or 22 with the [sshd front door](index.md#put-sshd-in-front-of-vole).
These instructions install the same Vole package as the server but enable only
`vole-runner.service`.

## Create a runner with cloud-init

From a Vole source checkout on your computer:

### 1. Render the runner's first-boot configuration

```sh
cd deploy/cloud-init
FORGE_HOST=forge.example.com \
SSH_PORT=22 \
VOLE_PACKAGE_URL=https://rodent.software/vole/releases/v0.2.0/artifacts/vole_0.2.0-1_amd64.deb \
  ./render.sh runner > runner-user-data.yaml
```

Use the same `SSH_PORT` as the forge: `22` for its sshd front door, `2222` for
Vole's own listener. The rendered runner takes its remote and its `ssh-keyscan`
from it, so a mismatch fails the first lease.

`render.sh` requires `envsubst`, provided by `gettext-base` on Debian and Ubuntu
or `gettext` on other distributions. Inspect the rendered file before using it.

### 2. Create the machine

Create a machine with your provider and paste `runner-user-data.yaml` into its
user-data or cloud-config field. Use the same Ubuntu or Debian image and package
architecture. Allow inbound shell SSH on port 22 only from your addresses; the
runner makes outbound connections to the forge and container registries.

Size memory for `RUNNER_JOBS × RUNNER_MEMORY`. Leave additional room for the
runner and host, and size disk for saved checkouts, caches, and OCI images.
Image storage is bounded by the runtime's own prune: `--image-max-age` (default
`168h`) sets the age, `0` keeps every image, and `--container-pull never` keeps
every tagged image because that runner cannot fetch one again.

### 3. Wait for first boot

Setup output is in `/var/log/vole-runner-first-boot.log` on the runner. The
configuration creates an unprivileged `ci-runner` user, installs rootless Podman,
generates the runner's SSH key, pins the forge's host key, and enables the
service.

First boot pins the first host key returned by `ssh-keyscan`. Before allowing
production jobs, compare `/etc/vole/runner_known_hosts` with the forge's host key
fingerprint through a trusted channel. Replace the file if it does not match.

### Runner cloud-init settings

| Variable | Default | Purpose |
|---|---|---|
| `FORGE_HOST` | required | Forge DNS name; `SSH_PORT` decides what SSH means |
| `SSH_PORT` | `2222` | `22` reaches the instance through its sshd, with no port in the remote |
| `VOLE_PACKAGE_URL` | required | Debian package URL from the [current stable release](https://rodent.software/vole/channels/stable) |
| `RUNNER_HOSTNAME` | `vole-runner` | Machine host name |
| `RUNNER_RUNTIME` | `podman` | OCI runtime |
| `RUNNER_NETWORK` | `bridge` | Maximum network offered to jobs |
| `RUNNER_DIR` | `/var/lib/vole-runner` | Checkouts, caches, and runner home |
| `RUNNER_LABEL_NAMES` | `linux` | Space-separated labels matched by `runs-on` |
| `RUNNER_JOBS` | `1` | Concurrent job slots |
| `RUNNER_MEMORY` | `4G` | Memory limit per job container |
| `RUNNER_PIDS` | `2048` | Process limit per job container |
| `RUNNER_TMPFS` | `1G` | Memory-backed `/tmp` size per job |
| `RUNNER_DISK_RESERVE` | `2G` | Free space preserved below `RUNNER_DIR` |

The unit's `MemoryMax=90%` is a host-level backstop, not a replacement for
per-job limits. [Running several jobs at once](../runner.md#running-several-jobs-at-once)
explains how to size concurrent slots.

## Use an existing machine

Install Vole with the
[Debian or Ubuntu package repository](../install.md#debian-or-ubuntu). Then
install rootless Podman and create a dedicated account:

```sh
sudo apt install podman slirp4netns fuse-overlayfs uidmap
sudo useradd --create-home --home-dir /var/lib/vole-runner \
  --shell /usr/sbin/nologin ci-runner
sudo usermod --add-subuids 100000-165535 \
  --add-subgids 100000-165535 ci-runner
sudo install -d -o ci-runner -g ci-runner -m 0700 \
  /var/lib/vole-runner/.ssh
sudo -u ci-runner ssh-keygen -q -t ed25519 -N '' \
  -f /var/lib/vole-runner/.ssh/id_ed25519
```

Pin the forge's host key. Confirm the fingerprint through a trusted channel
before relying on it. Without the front door Vole's own listener answers on 2222;
with it, sshd answers on 22 and the entry is a plain host name:

```sh
ssh-keyscan -p 2222 forge.example.com \
  | sudo tee /etc/vole/runner_known_hosts
```

```sh
ssh-keyscan forge.example.com \
  | sudo tee /etc/vole/runner_known_hosts
```

Write `/etc/vole/runner.env`. Drop the port from `--remote` on a front-door
instance:

```sh
sudo tee /etc/vole/runner.env >/dev/null <<'EOF'
VOLE_RUNNER_ARGS=--remote ssh://git@forge.example.com:2222 --container-runtime podman --container-network bridge --container-memory 4G --container-tmpfs 1G --disk-reserve 2G --dir /var/lib/vole-runner --known-hosts /etc/vole/runner_known_hosts --label linux
EOF
sudo systemctl daemon-reload
sudo systemctl enable --now vole-runner
```

Add `--jobs <n>` for concurrent jobs and size the machine for that many
containers. The file is split at spaces, so keep all arguments on one line.
`systemctl status vole-runner` and `journalctl -u vole-runner` report runtime
probe and connection failures.

## What the package configures in the container runtime

The package installs two system-level Podman drop-ins for the runner:

| File | Purpose |
|---|---|
| `/etc/containers/registries.conf.d/50-vole-runner.conf` | Resolves short image names through `docker.io`; the image digest still pins the content |
| `/etc/containers/containers.conf.d/50-vole-runner.conf` | Uses `cgroupfs` because a system service has no systemd user manager for rootless Podman |

A site can override these with a later file such as `99-site.conf`. The runner
unit permits setuid user-mapping helpers with `NoNewPrivileges=false`; rootless
runtimes need them. Job isolation comes from the container, while the rest of the
unit's hardening remains in place.

These settings describe the shipped system unit. A custom user unit needs a
systemd user session and a different cgroup and runtime-directory arrangement;
do not combine its assumptions with the packaged unit.

## Register and authorize the runner

Copy the runner's public key into a new bot account on the forge:

```sh
ssh root@<runner-address> cat /var/lib/vole-runner/.ssh/id_ed25519.pub \
  | vole admin --remote ssh://git@forge.example.com:2222 \
      account create ci-runner-1 --bot --key -
```

Authorize that bot for each repository it should build:

```sh
vole admin --remote ssh://git@forge.example.com:2222 \
  acl set-role demo ci-runner-1 runner
```

The runner role lets it lease jobs, report checks that count, and publish the
repository's site and declared artifacts. It is above `reader` and `contributor`,
so the bot can clone the repository and use its own contributor branch. It is
below `maintainer`: it cannot move a shared branch, triage, or approve. Maintainers and
admins are runners implicitly, so they need no separate entry. Repeat the command
for additional repositories; registration alone does not authorize every
repository.

A repository whose workflow declares `pages:` or `artifacts:` needs this role for
the runner that builds it. The old `acl runners` allowlist is gone; an existing
entry moves to the runner role when the rules are read.

A bot cannot sign in to the browser or become an instance admin. This prevents a
runner key from acquiring the implicit trust granted to admins.

## Verify the runner

1. Open **Admin → Runners** on the forge. The runner's slots should appear as
   connected.
2. Push a commit that triggers a workflow. The run page should name this runner
   and show whether its result counts.
3. If the job remains queued, check that its `runs-on` labels and `network:`
   request match this runner, then inspect `journalctl -u vole-runner`.

The first `systemctl stop vole-runner` stops new leases and waits for active jobs
to report, up to the unit's 60-second stop timeout. See
[Stopping a runner](../runner.md#stopping-a-runner) before changing that limit.

## Upgrade

Upgrade the forge first, then each runner:

```sh
sudo apt install ./vole-<new-version>.deb
sudo systemctl restart vole-runner
```

## Next

- [Runner reference](../runner.md) — execution isolation, network, cache, logs,
  and queue behavior.
- [Workflows](../workflows.md) — define jobs that use this runner.
