# Runners

A runner leases jobs over SSH and executes each one in a Paca VM on its own host.
There is no container runtime in the path: a Linux job runs in a Linux microVM,
a macOS job runs in a prepared macOS guest, and a Windows job runs in a prepared
Windows guest on a Windows Hyper-V/HCS host. Keep the runner separate from the
forge server: the forge queues and records work, while the runner owns Paca, its host-local image
cache, the job caches, and trusted checkouts.

## Set up a runner {: #start-a-runner }

A runner leases jobs over SSH and executes each one in a Paca VM on its own host.
There is no container runtime in the path: a Linux job runs in a Linux microVM,
a macOS job runs in a prepared macOS guest, and a Windows job runs in a prepared
Windows guest on a Windows Hyper-V/HCS host. Keep the runner separate from the
forge server: the forge queues and records work, while the runner owns Paca, its host-local image
cache, the job caches, and trusted checkouts.

### One-command setup on Linux and macOS

On a supported Linux host (Debian or Ubuntu, Fedora/RHEL/Rocky/AlmaLinux, or
Arch), run the bootstrap as root:

```sh
curl -fsSL https://rodent.software/vole/channels/stable/runner-install.sh \
  | sudo sh -s -- \
      --remote ssh://git@forge.example.com:2222 \
      --repo vole --repo paca \
      --jobs 2
```

On macOS, run the same script as the login account that will own the runner;
it installs a per-user LaunchAgent instead of a systemd service:

```sh
curl -fsSL https://rodent.software/vole/channels/stable/runner-install.sh \
  | sh -s -- \
      --remote ssh://git@forge.example.com:2222 \
      --repo vole --repo paca
```

The script installs Vole and Paca from their release channels, installs Paca's
Linux guest assets with `paca assets install-linux`, sets up the Linux runner
account and KVM access or the macOS LaunchAgent, pins the forge's SSH host key,
writes the runner configuration, and starts the service. It is safe to rerun to
reconfigure the machine. Useful options:

- `--version v0.2.0` pins both Vole and Paca to that release; `--channel`
  selects a different release channel.
- `--repo`, `--label`, and `--guest` are repeatable; `--jobs`, `--network`,
  `--memory`, `--cpus`, and `--disk-reserve` size and restrict the runner.
- `--dry-run` prints the plan without changing the machine.
- `--check` verifies an installed runner: binaries, guest assets, KVM access,
  SSH key, host-key pin, configuration, and service state.
- `--account` changes the bot name printed in the registration commands.

The script prints the runner's public key and the `vole admin` commands that
create its bot account and grant the `runner` role.

On Windows, install Paca and its Linux HCS assets with
`paca assets install-linux` (they land under `%ProgramData%\Paca\assets\linux`
as `vmlinuz` and `paca-initramfs.cpio.gz`), then follow
[CI runners on Windows](deploy/windows.md#ci-runners-on-windows). A Windows amd64
runner offers `windows/amd64` jobs and, when those assets are installed,
`linux/amd64` jobs through HCS direct kernel boot. Windows jobs also need Hyper-V
and membership in Hyper-V Administrators.

### What the runner needs

- **Linux host:** KVM (`/dev/kvm`), Paca, and Paca's Linux guest assets
  (installed with `paca assets install-linux`, which downloads the signed release
  archive for the host architecture);
- **Apple silicon host:** Paca, Linux guest assets if it also serves Linux
  jobs, and macOS 27 or newer plus the Virtualization.framework entitlement when
  building macOS job images from scratch;
- **Windows host:** Hyper-V, membership in Hyper-V Administrators, Paca,
  Paca's Linux HCS assets for Linux jobs, and `paca.exe` on the runner account's
  `PATH` or `PACA_BIN`;
- network access to the instance's SSH listener and to bootstrap media URLs for
  first-time image builds;
- an SSH key readable only by the runner's service user;
- a bot account with the `runner` role on each repository it builds.

If you prefer to install the packages yourself, install
[Vole](install.md) and [Paca](https://rodent.software/paca/install/), then run
`paca assets install-linux` and configure the account, host key, and service as
described in [Deploy on Linux](deploy/linux.md#set-up-a-runner-on-linux). Ubuntu
and Debian hosts also need `virtiofsd`; `runner-install.sh` installs it for you.

## Who can run jobs and report results {: #who-can-run-jobs-and-report-results }

A runner leases work as an account with the `runner` role on the repository.
Maintainers and admins are runners implicitly. A bot account is the normal
choice: it cannot sign in to the browser, approve a request, or push a shared
branch.

### Register and authorize the runner

Create a bot account and grant the role per repository:

```sh
vole admin account create ci-runner-1 --bot --key ci-runner-1.pub
vole admin acl set-role demo ci-runner-1 runner
```

If the public key is on the runner host, copy it through standard input instead:

```sh
ssh root@<runner-address> cat /var/lib/vole-runner/.ssh/id_ed25519.pub \
  | vole admin --remote ssh://git@forge.example.com:2222 \
      account create ci-runner-1 --bot --key -
```

Repeat `acl set-role` for every repository the runner should build. Creating the
bot alone grants no repository access.

The `runner` role lets the bot clone the repository, lease jobs, report checks
that count, and publish declared sites and artifacts. It cannot push shared
branches, triage, or approve requests. Maintainers and admins are runners
implicitly. Bots cannot sign in to the browser or become instance admins.

Keep one long-lived key per machine. Remove the key or retire the account to
revoke the machine. A job using `acts-as:` receives a separate per-run credential
that cannot lease work; uploads after the steps still use the runner account.

!!! warning "The runner receives declared secrets"
    Every job can read the repository secrets it declares. Granting the runner
    role trusts both the machine and the people controlling it, not only its
    hypervisor.

### Host key verification

The runner refuses unknown or changed instance host keys. Run these commands as
the runner's service user so `~/.ssh/known_hosts` is the file it reads:

```sh
ssh-keyscan -p 2222 forge.example.com >> ~/.ssh/known_hosts
ssh-keygen -lf ~/.ssh/known_hosts
```

Compare the fingerprint with the instance's public host key before starting the
runner. With the system sshd on port 22, scan without `-p`:

```sh
ssh-keyscan forge.example.com >> ~/.ssh/known_hosts
```

The resulting entry is `forge.example.com`, not `[forge.example.com]:2222`. Pin
the endpoint the runner will actually use.

`--known-hosts <path>` selects another readable file.
`--insecure-host-key` accepts any key and is only for throwaway tests.
`VOLE_KNOWN_HOSTS` and `VOLE_INSECURE_HOST_KEY` apply the corresponding policy to
other Vole remote commands. The runner applies its policy to both the control
channel and Git commands; a caller-provided `GIT_SSH_COMMAND` cannot disable it.

### Start the runner

Start with one job slot:

```sh
vole runner --remote ssh://git@forge.example.com:2222 \
  --network bridge \
  --memory 4G --cpus 2 \
  --known-hosts ~/.ssh/known_hosts \
  --guest linux/amd64
```

`--guest` names the platform/architecture pairs this machine advertises, in the
runner's `linux/amd64` spelling. Without it the runner derives them from what its
host and Paca can boot, so `--guest linux/amd64` is only needed to restrict that
set or to be explicit.

With sshd on port 22, use `--remote ssh://git@forge.example.com` instead.

At startup the runner probes `paca version`. It refuses to serve when Paca is not
installed. `--policy` sources are validated at startup too, and require
`--network bridge`; a bad operator policy is a startup error rather than an
unrestricted job. A Linux job also needs the guest assets; a missing kernel,
initramfs, or Cloud Hypervisor fails the job with a sentence instead of a
half-started VM.
The runner reuses Paca's host-local images and prunes unused ones older than
`--image-max-age` (default `168h`; `0` keeps every image).

Useful variations:

```sh
# Let jobs request a NAT network for downloads.
vole runner --remote ssh://git@forge.example.com:2222 --network bridge

# Add an operator default-deny egress layer that jobs cannot widen.
vole runner --remote ssh://git@forge.example.com:2222 \
  --network bridge --policy closed

# Advertise a Linux/arm64 guest and restrict the repositories it serves.
vole runner --remote ssh://git@forge.example.com:2222 \
  --guest linux/arm64 --repos demo --repos docs

# Run one job and exit.
vole runner --remote ssh://git@forge.example.com:2222 --once
```

## Platform and architecture {: #platform-and-architecture }

A workflow declares the guest it runs in with one slug, such as
`guest: linux-amd64`.
A runner advertises the pairs it can actually boot; the scheduler only leases a
job to a runner that offers its pair, before any image is built.

The default set is derived from the host and the executor, not from the host
alone: a Linux host offers `linux/<host arch>`, a macOS arm64 host offers
`macos/arm64` plus `linux/arm64`, and a Windows amd64 host offers `windows/amd64`
plus `linux/amd64` when its Linux assets are installed. A Linux pair is only
advertised when Paca's Linux guest assets and hypervisor are installed, because
a runner that claims a guest it cannot boot takes the job and fails it. Windows
guests are offered only on Windows Hyper-V/HCS hosts. `--guest` replaces the set,
which is what an operator uses to restrict a machine or to expand it
deliberately. The executor still checks the image's own guest against the job
before a VM starts, so an incorrect expansion fails the job rather than silently
running the wrong guest.

```sh
# Default: whatever this host and Paca can boot.
vole runner --remote ssh://git@forge.example.com:2222

# Restrict this machine to Linux/amd64 work.
vole runner --remote ssh://git@forge.example.com:2222 --guest linux/amd64
```

A job with `runs-on` must find every label it requests. `--repos` only narrows
access the account already has. The default network offering is `none`; bridge
networking gives a Linux guest its NAT device and a macOS guest its NAT device.
`--dir` selects checkout and cache storage. The
[CLI reference](cli.md#runner) lists every option.

| Variable | Meaning |
|---|---|
| `PACA_BIN` | Paca binary. Default: `paca` on `PATH`. |
| `PACA_HOME` | Paca state directory. Default: `~/.paca`, or `%ProgramData%\Paca` on Windows. |
| `PACA_VIRTIOFSD` | virtiofsd binary for Linux guests. |
| `PACA_LINUX_KERNEL` | Override the kernel path for Linux guests. |
| `PACA_LINUX_INITRAMFS` | Override the base initramfs path for Linux guests. |
| `PACA_CLOUD_HYPERVISOR` | Override the Cloud Hypervisor binary. |
| `PACA_KNOWN_HOSTS` | Paca's SSH known-hosts file. |
| `PACA_SSH_COMMAND` | Paca's SSH command override. |

## Linux jobs

A workflow's `image-file:` names a self-contained PacaFile under `.vole/images`.
On first use the runner runs `paca build` on the pinned definition: Paca
downloads and verifies catalog media if needed, installs the rootfs with a
disk-backed overlay, runs the build steps, and writes the local image named from
a digest of the build-affecting fields. Later jobs with the same fields reuse
that image, including after comment or formatting edits.
Vole keeps no image store and does not pull prebuilt images. The image's `PATH`
and other process environment become the job's default environment. Steps run as
root inside the disposable guest; the rootfs itself is never written, and the VM
is discarded when the job ends.

Guest paths:

- `/workspace` is the checkout, copied in before the first step and copied back
  before artifacts are read. A Git LFS repository arrives with pointer files; a step
  that needs the asset bytes runs `git lfs pull` with `git-lfs` installed in the job
  image and, for a private repository, a job `acts-as:` credential that may read the
  repository's LFS objects;
- `/cache` is the reusable job cache;
- `/run/vole` contains the event and the run credential; when a job declares
  secrets, `/tmp/vole-secrets.env` is the file each step sources. A job using a
  shared job definition also sees the pinned library `.vole/` tree read-only at
  `/opt/vole-library`, exposed as `$VOLE_LIBRARY_ROOT`.

### Linux guest credential and secret contract

Before the first workflow step, Vole runs a root setup step in every Linux guest
that makes the credential, event, and secrets root-only. Paca exposes the run
directory and secret staging as host-backed shares, which report the runner
account's host uid and mode inside the guest; Vole copies those files to
guest-local storage, detaches the shares, and sets ownership and modes as root.
The resulting contract is:

| Path | Owner | Mode | Read by |
|---|---|---|---|
| `/run/vole` | `root:root` | `0700` | root |
| `/run/vole/id_bot` | `root:root` | `0600` | root |
| `/run/vole/event.json` | `root:root` | `0600` | root |
| `/run/vole/known_hosts` | `root:root` | `0644` | inside the root-only `/run/vole` directory |
| `/tmp/vole-secrets.env` | `root:root` | `0600` | root; present only when the job declares delivered secrets |

Vole also unmounts and removes Paca's `/paca/secrets` staging tree in the guest,
so an unprivileged uid cannot reach the secret through the share even when that
uid matches the runner account's host uid. Steps run as root and can read all
three files as before.

Image authors should not create files or symlinks at these paths and should not
expect a non-root process to read them directly. A sandboxing wrapper that runs
the agent or another process under an unprivileged uid must pass credentials by
a root-owned helper or inherited file descriptor, not by loosening the mode or
ownership of these paths; the contract is enforced on every Linux guest before
any step starts. `known_hosts` is not a secret and may be copied by root, but it
stays inside the mode-`0700` run directory so non-root processes cannot traverse
to it.

`network: none` starts the VM without a network device. `network: bridge` gives
it Paca's NAT device. `--memory` and `--cpus` become the VM's settings; a job
that asks for more than its runner offers is refused before it starts.

Service containers are not available: a Paca VM has no sidecar to start one in, so
a workflow that declares `services:` fails validation before an image is prepared
or a guest is created. Start the server in a step and wait for it, or build it into
the job's image.

Every image build, VM create, workspace copy, and step runs under a bounded
operation deadline and keeps the job lease alive while it runs. The runner kills
the whole Paca process tree on timeout, cancellation, or lease loss, removes the
failed VM, and retries a transient guest-boot failure once after cleanup. Periodic
reconciliation removes `vole-*` guests that are not owned by an active slot, so a
crashed runner or a wedged cleanup does not leave a VM behind until restart.
`verify` and `web-ui` jobs also declare a bounded job retry for setup failures.

## macOS jobs with Paca {: #macos-jobs-with-paca }

A macOS job names an `image-file:` PacaFile that builds the guest from scratch on
the runner:

```yaml
jobs:
  test:
    guest: macos-arm64
    image-file: macos-base
    network: bridge
    steps:
      - run: sw_vers
```

The image must contain the guest agent and `/bin/sh`; a scratch recipe installs
the guest agent during bootstrap and can install the Command Line Tools in its
build steps. The runner needs macOS 27 or newer and a Paca binary with the
Virtualization.framework entitlement for the first build. There is no remote
image pull command and Vole adds no second credential.

Each job starts a fresh VM and cold boots the prepared image. `/cache` and
`/run/vole` are live shares attached when the VM starts, and `/workspace` is
copied in and back out. A job with delivered secret values gets its secrets
through Paca's read-only secret mount.

Each step runs as the guest's `admin` user through `paca exec`. Use `--jobs 2` to
match the tested two-concurrent-VM budget; the runner removes stale `vole-*` runs
on startup and reconciles them periodically while it runs. The image must provide
`/bin/sh` and the toolchain the steps need; for Xcode, build and prepare an image
that has Xcode, not just the Command Line Tools.

## Windows jobs with Paca {: #windows-jobs-with-paca }

A Windows job names an `image-file:` PacaFile that builds the VHDX from the
Windows ISO and installs Paca's guest agent as the `paca-agent` service:

```yaml
jobs:
  test:
    guest: windows-amd64
    image-file: windows-base
    steps:
      - run: Get-ComputerInfo | Select-Object WindowsProductName
```

Windows guests run only on a Windows amd64 host with Hyper-V; Linux and macOS
hosts do not offer them. Vole passes `--network nat` for a job that asks for
`network: bridge` and `--policy` layers for a job with a policy, and omits Paca's
`--user` selection because Windows guests run as the guest's configured
administrator.

The guest paths are `C:\workspace`, `C:\cache`, and `C:\run\vole`. Paca caches
the installed Windows base on the runner and keeps rebuilt images as VHDX chains
over that base, so changing a definition reuses Windows Setup and writes only
the new diff; each job still runs in a fresh disposable whole-disk view over
the prepared image. Secrets are
mounted read-only at `C:\run\vole-secrets.env` as PowerShell
`$env:NAME = 'value'` assignments, and credentials use
`C:\run\vole\id_bot` and `C:\run\vole\known_hosts`. Each step runs with
PowerShell (`powershell.exe -NoProfile -NonInteractive -Command`). Local
`vole workflow run` uses the same layout.

## Verify the runner

1. Open **Admin → Runners**. The runner's slots should appear as connected.
2. Push a commit that triggers a workflow. The run page should name this runner
   and show whether its result counts.
3. From a clone, inspect the result with `vole run list` and
   `vole run show <run-id>`.
4. If the job remains queued, check its `guest`, its
   `runs-on` labels and `network:` request, then inspect
   `journalctl -u vole-runner` on the packaged host.

The first `systemctl stop vole-runner` stops new leases and waits for active jobs
to report, up to the unit's 60-second stop timeout. See
[Stopping a runner](#stopping-a-runner) before changing that limit.

### Upgrade a runner

Upgrade the forge first, then each runner with the same package repository used
to install it. For Debian or Ubuntu:

```sh
sudo apt update && sudo apt upgrade vole paca
sudo systemctl restart vole-runner
```

Paca's Linux guest assets are not replaced by the package; update them with
`sudo paca assets install-linux --force` after a Paca upgrade, or rerun
`runner-install.sh`.

## Scheduling and the queue {: #scheduling-and-the-queue }

The forge queues one run per job. A job is only leased to a runner that
advertises its guest; a job with `runs-on` also needs
every requested label, a job with `network: bridge` needs a runner that offers
bridge networking, and a job with an egress policy (`policy:`/`policy-file:`) also
needs a runner that advertises policy enforcement. A queue that never matches a
runner stays queued; `vole run list` and the Admin → Runners page show which slots
are connected.

## Running several jobs at once

`--jobs <n>` creates independent job slots:

```sh
vole runner --remote ssh://git@host:2222 --jobs 4 --memory 4G --cpus 2
```

Each slot has its own SSH session and appears separately on the Admin page. The
slots share saved checkouts, images, and applicable cache namespaces, but not VMs
or working trees.

Size the host for `n` times the per-VM memory and CPU limits. Each idle slot also
consumes an SSH connection. Losing one connection requeues that slot's job after
its lease expires while the other slots reconnect independently.

With `--once --jobs 4`, the runner starts up to four jobs, waits for them, and
exits. Jobs of the same repository, trust namespace, and image share `/cache`;
use toolchains that tolerate concurrent cache access or separate stateful jobs.

## Stopping a runner

The first `SIGTERM` or Ctrl-C stops new leases and lets active jobs finish and
report. A second signal terminates the process immediately. The packaged systemd
unit waits 60 seconds by default:

```sh
sudo systemctl edit vole-runner
```

Set a longer `[Service]` `TimeoutStopSec` when jobs should outlive that window.
Without a clean report, the job becomes eligible for another attempt after its
lease expires.

## How a job runs

The runner creates one Paca VM per job, and removes it afterward. The runner
process, its SSH key, trusted saved checkout, and result channel remain on the
host.

Each job receives a fresh clone of the saved repository, so Git hooks and working
tree changes do not leak into another job. Before the first step the runner also
fetches any pinned named artifact inputs from the instance over the same
authenticated object transfer as uploads, verifies their manifest, size, and
SHA-256, and materializes them at their declared checkout paths (refusing
collisions and symlinks). The VM has:

- no host mount other than the job tree, cache, pinned event directory, and (for
  a job using a shared job definition) the read-only pinned library tree;
- no SSH agent, host environment, or added capabilities;
- the guest kernel as its isolation boundary;
- a writable rootfs overlay that is discarded afterward;
- the job's declared network only.

Non-push events place `event.json` under `/run/vole` and set `VOLE_EVENT`,
`VOLE_EVENT_ACTION`, and `VOLE_EVENT_PATH`. When a job declares secrets, Vole
renders them for that attempt into a mode-`0600` file in a private mode-`0700`
host directory outside `/run/vole`, passes that source to Paca to mount at
`/tmp/vole-secrets.env`, and removes its host copy as soon as the VM is created
(and on every failure or cancellation path). Paca stages its own read-only copy,
excludes it from image commits and cache snapshots, and removes it when the VM
stops. The runner sources `/tmp/vole-secrets.env` before each step, keeping
values out of command arguments. On Linux guests Vole localizes the event,
credential, and secrets file into guest-local root-owned storage and detaches
the host shares before the first step; see
[Linux guest credential and secret contract](#linux-guest-credential-and-secret-contract).
There non-root processes cannot read the credential or secrets, while root steps
read them normally. On macOS and Windows guests every process in the VM can read
the delivered secrets file. Log masking is best effort: a value copied into an
artifact, site, or release file is published.

The run page shows the runner's work before the first step — the clone, pinned
artifact inputs, the image build, and the environment — as its **Set up runner**
step. Named artifact sets are uploaded with the attempt and keep their manifest
digest and executable bits for later jobs or workflow-run-triggered workflows.
The step carries the machine's own output and how long it took, so a job that
stops there shows its error where the build output is, and a running job shows
the image build as it happens. For a job using a shared job definition the setup
log also names the pinned library repository, definition path, commit,
definition digest, materialized files digest, and secret alias/source names
(never values). A runner that does not report that library provenance for a
definition-pinned job is refused rather than having its record backfilled by the
server, so an older runner cannot record a definition it never materialized as
successful.

## Network

`--network` states the most networking this runner offers: `none` by default or
`bridge`. The job's `network:` field selects what the VM gets:

| Job request | Bridge-capable runner | None-only runner |
|---|---|---|
| Unset | bridge | none |
| `none` | none | none |
| `bridge` | bridge | job is not leased |
| Any `policy`/`policy-file` | job is not leased unless the runner advertises policy support | job is not leased |

A bridge request waits for a capable runner rather than silently running without
its required network. A `none` request remains isolated on either runner.

### Egress policy

A workflow declares a job's policy with `policy:` (a preset `closed`/`open`, a
file reference, or an inline v1 policy) or `policy-file:` naming a file under
`.vole/policies/`. Vole validates and pins the declaration when a run is queued,
and only leases the job to a runner whose executor reports policy support. An
unsupported or invalid policy is refused with a clear setup error; it never falls
back to unrestricted NAT. See [workflow egress policy](workflows.md#egress-network-policy)
for the schema and examples.

`--policy <preset|file>` on the runner is an operator layer. Repeat it to add
several; it requires `--network bridge` and applies to every networked job on that
machine, layered with the job's own policy. Paca merges layers monotonically:
explicit denies win and a `default: deny` in any layer remains binding, so a
repository policy cannot widen an operator's policy. With no policy from either
side, a bridge job keeps the existing unrestricted NAT behavior.

Policy load and validation errors appear in the **Set up runner** step log before
any VM starts. When a policy is active, the setup log names the layers and points
at the decision log with `paca network log <run>` (the run's `network.jsonl` under
Paca's state directory); it records destination IP, port, protocol, action, and
rule matches, never payloads, DNS names, or secret values. Windows HCS guests
enforce policy through HCN endpoint ACLs and record the policy load but not
per-flow decisions.

!!! warning "Policy limits and trust boundary"
    Paca policy is a host-enforced L3/L4 IP/CIDR filter on destination address,
    port, and protocol. It does **not** inspect DNS names, TLS SNI, HTTP hosts,
    payloads, or paths, and domain allowlists are not supported; DNS resolution
    is not an enforcement boundary. It does not restrict Paca `--share` or
    `--publish`, and it does not replace VM isolation. Networked repository code
    that is allowed to reach an address still reaches every service on that
    address and port, including internal services and the instance if allowed.
    Review workflow changes, policy changes, and image builds before allowing
    contributor CI. A no-network job cannot exfiltrate over the network, but it
    can still publish declared artifacts or sites.

## Shared job definition libraries

A job using `uses:` executes a shared job definition from a public library
repository at a full commit SHA or branch/tag ref (resolved once at queue time to
its exact commit). Definitions live directly under
`.vole/jobs/<name>.yaml` or `.yml`; `.vole/workflows` paths are rejected. The
server resolves the library before queueing and pins the definition path, exact
commit, definition blob and SHA-256 digest, and the entire `.vole/` tree's files
and digest into the job. The runner never resolves a ref or fetches the library
itself, so a later library commit cannot affect an already-queued job.

Before starting the VM the runner materializes those pinned bytes under a fresh
host directory, preserving executable bits and making files and directories
read-only. It attaches that directory as a read-only share at `/opt/vole-library`
(`C:\vole-library` on Windows guests) and sets `VOLE_LIBRARY_ROOT` to that guest
path. The caller repository remains the normal checkout at `/workspace`
(`C:\workspace` on Windows). The materialized tree contains only regular files
from `.vole/`: no `.git` metadata, no library credentials, and no caller secret
values. The server applies strict caps before pinning (256 files and 1 MiB total)
and rejects traversal, control characters, Windows-unsafe names, case-variant
`.git` metadata, overlong paths, and paths that collide under ASCII
case-insensitive comparison (including file/directory ancestor collisions).
Library paths are ASCII-only in v1 and each component is limited to ASCII
letters, digits, `.`, `_`, and `-`; each path component is at most 255 bytes and
a complete relative path is at most 240 bytes, keeping the materialized Windows
guest path within the legacy `MAX_PATH` limit. The runner revalidates the digests
and file list before writing anything.

Jobs that do not use `uses:` do not get a library share, do not get
`VOLE_LIBRARY_ROOT`, and keep the same environment, records, caches, and log
output as before. `VOLE_LIBRARY_ROOT` is a reserved environment variable, so a
workflow cannot override it.

A local definition referenced inside the shared job definition (for example
`image-file: agent`) is resolved from the same pinned library commit's
`.vole/images/agent.yaml` and pinned with the job. Cross-repository image
mappings inside the shared job definition remain supported and follow the same
public-only resolution rules as other shared images.

## Images and image builds

Every job names a PacaFile under `.vole/images`, either locally or through a
cross-repository `image-file: {repo, path, ref}` reference, where `ref` is a full
commit SHA or a branch/tag ref resolved once at queue time to its exact commit.
Vole stores no images: the server resolves and validates the definition at
queue time from public source repositories only, anonymously in every queue path
(including pushes, dispatch, events, combined results, Allow CI, and
reconciliation), then hands the runner the pinned Pacafile text and its digest.
Shared image sources must be public in this version; private shared images are
not supported yet. A missing, private, or otherwise inaccessible source returns
the same non-disclosing error. A resolution failure skips only the affected job
and is logged with the actual problem, so it does not suppress unrelated jobs or
local-image workflows. The runner never resolves a referenced ref or fetches a
branch or tag; it builds the pinned text with
`paca build` on the first job that needs it and Paca writes the host-local image
named from a structural digest of the build-affecting fields. A local
`image-file` inside a shared job definition is resolved from the pinned library
commit and pinned the same way, with library repository/path/commit provenance. Later jobs with
the same fields reuse that image; comments, formatting, and the definition name
do not force a rebuild. Referenced images show provenance as `repo:path@commit`,
or `repo:path@ref (resolved <commit>)` for a mutable ref, alongside the digest
on run pages and in setup logs. A definition downloads its
catalog source media into `<PACA_HOME>/cache/bootstrap/` (resuming interrupted
transfers) and verifies its SHA-256 before installing. Runners need a Paca
binary with catalog and scratch bootstrap support; `paca source list` /
`paca source prune` manage the media cache on the runner.

Concurrent jobs needing the same definition share one build. Waiting jobs keep
their leases alive, and all waiting jobs receive the same build error if it
fails.

Image storage belongs to Paca on the runner host. `--image-max-age` (default
`168h`; `0` keeps every image) runs Paca's prune at startup and every five
minutes. Images older than the age that no VM uses are removed. A prune pass that
races a job resolving or starting an image gives way to the job.

Image definitions execute code on the runner. Review contributor changes to
`.vole/images/` before allowing CI. Every definition is self-contained from
installation media; see the [image reference](workflows.md#image-reference).

## What a job may consume

| Channel | Bound and behavior |
|---|---|
| Logs | 32 MiB per attempt; the runner keeps the beginning and appends a truncation notice |
| Artifacts | At most 32 workflow patterns, 256 files, and 4 GiB per run, checked before upload |
| Coverage | One declared raw report per job, at most 32 MiB; uploaded like an artifact and parsed by the server |
| Job cache | `--cache-size` evicts whole least-recently-written namespaces; active namespaces are deferred |
| VMs | `--memory` and `--cpus` apply per VM, so parallel jobs multiply them |
| Checkout disk | `--disk-reserve` checks free space once per second and stops a job below the reserve |
| Images | `--image-max-age` prunes unused images older than the age (default `168h`; `0` keeps every image) |
| Shared job definition library | Only `.vole/` files, at most 256 files and 1 MiB total, with ASCII-only portable paths (components at most 255 bytes, relative path at most 240 bytes) free of traversal, unsafe characters, case-variant `.git` metadata and ASCII case aliases, materialized read-only and revalidated against pinned paths, modes, and digests |

Set an explicit memory limit; Paca's image default is 2 GiB. The disk reserve is
a detected threshold, not a hard filesystem quota. Put `--dir` on a dedicated
filesystem when a hard boundary is required.

The runner revalidates repository, commit, ref, path, artifact, coverage, environment,
policy, and step fields before acting on a lease. Absolute paths, traversal,
malformed commit ids, invalid policies, and values unsafe for a guest command are
rejected even if a server-side check was bypassed.

A job that declares `coverage:` writes that exact file in its checkout. After the
steps pass, the runner uploads it through the same object transfer as artifacts
and reports the pointer in its finish record. The server parses the stored bytes
into the run's coverage summary; the raw report is a GC root alongside artifacts
and counts against the repository's object quota.

## Caching

The runner mounts a job cache at `/cache` but sets no tool-specific variables.
Opt in through the image or job environment:

```yaml
jobs:
  test:
    guest: linux-amd64
    image-file: go
    env:
      GOCACHE: /cache/go-build
      GOMODCACHE: /cache/go-mod
    steps:
      - run: go test ./...
```

Common variables include `GOCACHE` and `GOMODCACHE` for Go, `CARGO_HOME`,
`npm_config_cache`, `PIP_CACHE_DIR`, `GRADLE_USER_HOME`, `NUGET_PACKAGES`,
`CCACHE_DIR`, and `XDG_CACHE_HOME`.

Cache paths are keyed by repository, trust, and image:

```text
<dir>/cache/<repo>/<direct|contrib>/<image>
```

Each contributor has a separate namespace inside a repository. Protected branches
never share with contributor branches, and a combined result derived from a
contributor retains that contributor's namespace. Image identity prevents one
toolchain from consuming another's cache.

Eviction removes whole namespaces rather than individual files. Active namespaces
are deferred until their jobs finish. `--no-cache` still mounts `/cache` but
empties that job's namespace afterward.

## Saved checkouts

The runner keeps one saved clone per repository under `--dir`. A job clones from
that copy and fetches only missing commits. The saved clone itself is never
mounted into a guest: the workflow's checkout is a copy with its own `.git`, so a
hook or a changed config dies with the job. `--git-cache-size` bounds the saved
checkouts; `0` keeps every one.
