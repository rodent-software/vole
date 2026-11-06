# CI runners

A runner is a machine that leases jobs from your instance over SSH, runs each job
in a container, and reports the result. Vole does not build on the forge's own
server: the machine that runs repository code is a machine you chose, with the OCI
runtime you installed on it.

The [deployment guides](README.md) can create one for you, or you can set one up
on a machine you already have. Either way there is one step only an admin can do,
and it is per repository.

## Let the deployment create one

Each Terraform configuration takes `-var runner=true` and creates a second machine
next to the forge: rootless Podman, an unprivileged `ci-runner` account, a pinned
host key, and `vole-runner.service` enabled and waiting for work.

```sh
cd deploy/terraform/hetzner
terraform apply \
  -var domain=forge.example.com \
  -var runner=true \
  -var "admin_ssh_public_key=$(cat ~/.ssh/id_ed25519.pub)" \
  -var vole_package_url=https://example.com/r/vole/releases/v0.2.0/artifacts/vole_0.2.0-1_amd64.deb

terraform output runner_setup
```

`runner_setup` prints the commands in the next section, filled in with the
addresses this apply created.

| Setting | Default | What it does |
|---|---|---|
| `runner` | `false` | Create the second machine |
| `runner_type` | same size as the forge | Server type or droplet size. Builds want memory; raise this before the forge's own |
| `runner_labels` | `["linux"]` | What this machine advertises. A job with `runs-on` only comes to a runner carrying every label it asks for |
| `runner_network` | `bridge` | Whether a job that asks for a network gets one. A job that fetches dependencies needs this; `none` means such a job waits for another runner instead |
| `runner_disk_gb` | `40` | AWS only. Container images and caches fill this, not the repositories |

The runner is not backed up. Its checkouts and caches are copies of what the
repositories already have, and everything it produces is stored by the instance.

## On a machine you already have

A runner needs an OCI runtime — rootless Podman is preferred, because membership
in the Docker group is effectively root on the host — and it needs to reach the
instance's SSH port.

```sh
# Render the runner's first-boot file, then paste it into the provider's user
# data field, or read it first and run the steps by hand.
cd deploy/cloud-init
FORGE_HOST=forge.example.com \
VOLE_PACKAGE_URL=https://example.com/r/vole/releases/v0.2.0/artifacts/vole_0.2.0-1_amd64.deb \
  ./render.sh runner > runner-user-data.yaml
```

On a machine you configure yourself, the package carries the unit, so it is three
steps: install it, set up the account the runtime needs, and fill in the
arguments.

```sh
sudo apt install ./vole_0.2.0-1_amd64.deb          # dnf on Fedora and RHEL
sudo useradd --create-home --home-dir /var/lib/vole-runner --shell /usr/sbin/nologin ci-runner
sudo usermod --add-subuids 100000-165535 --add-subgids 100000-165535 ci-runner
sudo apt install podman slirp4netns fuse-overlayfs uidmap
sudo install -d -o ci-runner -g ci-runner -m 0700 /var/lib/vole-runner/.ssh
sudo -u ci-runner ssh-keygen -q -t ed25519 -N '' -f /var/lib/vole-runner/.ssh/id_ed25519

# Pin the instance's host key. A runner executes repository code, so a host that
# can answer in the instance's place could send it any job.
ssh-keyscan -p 2222 git@forge.example.com | sudo tee /etc/vole/runner_known_hosts
```

Then put the arguments in `/etc/vole/runner.env`. The package ships an example
with each option explained:

```sh
sudo tee /etc/vole/runner.env >/dev/null <<'EOF'
VOLE_RUNNER_ARGS=--remote ssh://git@forge.example.com:2222 --container-runtime podman --container-network bridge --dir /var/lib/vole-runner --known-hosts /etc/vole/runner_known_hosts --label linux
EOF
sudo systemctl daemon-reload
sudo systemctl enable --now vole-runner
```

`systemctl status vole-runner` and `journalctl -u vole-runner` are where a runner
that is not taking work says why.

## Register the runner, then allow it on a repository

The runner's key is not an admin key. It becomes a bot account, and the
allowlist decides what it may build:

```sh
# The public key is on the runner; this copies it to the instance as a new bot.
ssh root@<runner-address> cat /var/lib/vole-runner/.ssh/id_ed25519.pub \
  | vole admin --remote ssh://git@forge.example.com:2222 \
      account create ci-runner-1 --bot --key -

# Per repository: let it take jobs, and give it read so it can clone.
vole admin --remote ssh://git@forge.example.com:2222 acl runners add demo ci-runner-1
vole admin --remote ssh://git@forge.example.com:2222 acl set-role demo ci-runner-1 read
```

This is the part that cannot happen at first boot: repositories do not exist yet,
and the allowlist is per repository. Add each new repository to it as you create
it, or the runner will sit idle while its jobs wait in the queue.

A bot cannot sign in to the browser and cannot be an instance admin. That second
part matters: admins count as trusted reporters, so a bot that was an admin would
make every result count whatever the allowlist said.

## Check that it works

- The Admin page's **Runners** tab (`/admin?tab=runners`) shows what is connected,
  what each runner is building, and how much is queued.
- Push a commit on a branch with a workflow. The run page shows which runner took
  it and whether the result counts.
- A run that executed on a runner outside the allowlist still exists and still
  says so; it just does not count for the branch.

## What to know before you give it a repository

**A runner can read every secret its jobs declare.** That is what running the job
means: the values arrive on the machine. If the machine is not yours, the secrets
are not either. This is also why an instance admin's machine should not be a
runner for a repository whose secrets it should not see.

**The allowlist is the control, not the container.** A job that escapes its
container finds a machine that can reach the instance and the internet. Keep the
runner on its own machine, run it as an unprivileged account, and give it no
credentials except the one key.

**Network is a per-job decision this machine permits.** A `bridge` runner still
gives a job that asks for none no network. What it cannot do is take the choice
away from a job, so a workflow you approve for a contributor branch is a workflow
that may reach the internet with whatever it can read.

**Disk fills where builds happen.** Container images, the `/cache` mount, and the
saved checkouts live under `--dir`. `--cache-size` (5 GiB) and `--git-cache-size`
(10 GiB) bound the last two; the images are the runtime's own storage, so size the
machine for them.

## Upgrading

The runner is the same package as the instance, and the two talk over a versioned
protocol. Upgrade the instance first, then the runner machines:

```sh
sudo apt install ./vole-<new-version>.deb
sudo systemctl restart vole-runner
```

## Next

- [Runners reference](../runner.md) — every option, the container defaults, caching,
  and how a lease is reported
- [Workflows](../workflows.md) — what a job asks a runner for, including `runs-on`
