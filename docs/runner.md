# Runner reference

A runner leases jobs over SSH, executes their steps in OCI containers, and
reports results to the instance. Use [Set up a runner](deploy/runner.md) for the
installation procedure and [Workflows](workflows.md) for job definitions. This
page defines the runner's execution, trust, storage, and queue behavior.

## Start a runner

A runner needs Docker, rootless Podman, or nerdctl and network access to the
instance's SSH listener. Rootless Podman is preferred because Docker-group
membership is effectively host root.

```sh
vole runner --remote ssh://git@host:2222 --container-runtime podman
vole runner --remote ssh://git@host:2222 --container-runtime podman --once
vole runner --remote ssh://git@host:2222 --label linux --label arm64
vole runner --remote ssh://git@host:2222 --repos demo --repos docs
```

These examples use Vole's own SSH listener on 2222. On an instance with the
[sshd front door](deploy/index.md#put-sshd-in-front-of-vole) the remote has no
port — `--remote ssh://git@host` — and nothing else about these commands changes.

`--label` advertises machine labels; a job must find every label in its
`runs-on`. `--repos` narrows the repositories the account may already serve and
cannot grant access. `--dir` selects checkout and cache storage, and `--once`
exits after the selected jobs finish.

At startup, the runner executes `<runtime> info` and refuses to serve if the
runtime cannot run containers. This prevents a broken machine from consuming a
job attempt before the first step. The probe does not pull an image and runs
again only when the runner restarts.

The [CLI reference](cli.md#runner) lists every runtime, resource, cache, and host
key option and its default.

## The runner's account

The SSH account behind a runner is its identity in logs, run records, and the
runner role. Create a bot and grant it the role per repository:

```sh
vole admin account create ci-runner-1 --bot --key ci-runner-1.pub
vole admin acl set-role demo ci-runner-1 runner
```

The runner role authorizes the account's results, lets it lease jobs, and lets it
publish the site and artifacts its jobs declare. It is above `reader` and
`contributor`, so the bot can clone a private repository and use its own
contributor branch. It is below `maintainer`, so it cannot move a shared branch,
triage, or approve. Maintainers and admins are runners implicitly, but bots
cannot be instance admins, preventing a runner key from acquiring instance-wide
trust.

A repository whose workflow declares `pages:` or `artifacts:` requires this role
for the runner that builds it. The old `acl runners` allowlist is gone; an
existing entry moves to the runner role when the rules are read.

Keep one long-lived key per runner machine, readable only by its service user.
Remove the key or retire the account to revoke the machine. This key belongs to
the runner process. A job using `acts-as:` receives a separate per-run credential
that cannot lease work. The site, artifact, and release writes after the steps run
in the runner process, so they use the runner account's role; the `acts-as`
credential covers the job's own steps, not those uploads.

A runner can read every secret declared by its jobs. Granting the runner role
therefore trusts both the machine and the people controlling it, not only its
container runtime.

## Host key verification

The runner verifies the instance against `known_hosts` and rejects unknown or
changed host keys. Pin the host out of band before starting it:

```sh
ssh-keyscan -p 2222 host >> ~/.ssh/known_hosts
vole runner --remote ssh://git@host:2222 --known-hosts ~/.ssh/known_hosts
```

When sshd is the front door the port is sshd's, and neither the scan nor the
remote names one:

```sh
ssh-keyscan host >> ~/.ssh/known_hosts
vole runner --remote ssh://git@host --known-hosts ~/.ssh/known_hosts
```

The entry for that is a plain `host`; the `[host]:2222` form belongs to Vole's own
listener and is unused in front-door mode. Pin the form the instance actually
answers on: a runner that scanned the wrong one refuses to connect rather than
trusting it.

`--known-hosts` selects another file. `--insecure-host-key` accepts any host and
is only for throwaway tests. `VOLE_KNOWN_HOSTS` and `VOLE_INSECURE_HOST_KEY`
apply the corresponding policy to other Vole remote commands too.

The runner applies its host-key policy to both the control channel and Git
commands. A caller-provided `GIT_SSH_COMMAND` cannot disable verification because
the runner's own SSH options take precedence.

## Running several jobs at once

`--jobs <n>` creates independent job slots:

```sh
vole runner --remote ssh://git@host:2222 --container-runtime podman --jobs 4
```

Each slot has its own SSH session and appears separately on the Admin page. The
slots share saved checkouts, images, and applicable cache namespaces, but not job
containers or working trees.

Size the host for `n` times the per-container memory, CPU, PID, and tmpfs limits.
Each idle slot also consumes an SSH connection. Losing one connection requeues
that slot's job after its lease expires while the other slots reconnect
independently.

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

The runner creates one job container and one container per declared service. It
removes them and their private network afterward. The runner process, its SSH
key, trusted saved checkout, and result channel remain on the host.

Each job receives a fresh clone of the saved repository, so Git hooks and working
tree changes do not leak into another job. The container has:

- no host mounts other than the job tree, cache, and pinned event directory;
- no Docker socket, SSH agent, host environment, or added capabilities;
- `no-new-privileges` enabled;
- a writable, executable tmpfs at `/tmp`;
- the runner user's numeric uid and gid by default;
- a writable container layer that is discarded afterward.

An image needs `/bin/sh` and POSIX `sleep`. Tools that look up a user name, such
as OpenSSH, also need a passwd entry for the numeric uid or an explicit
`--container-user`. Running the job as root lets it modify root-owned image
files, so the runner warns at startup when its own user is root.

Non-push events mount `event.json` under `/run/vole` and set `VOLE_EVENT`,
`VOLE_EVENT_ACTION`, and `VOLE_EVENT_PATH`. Jobs with secrets receive a
mode-`0600` `secrets.env` beside it. The runner sources that file before each
step, keeping values out of container arguments. It removes the directory with
the job.

## Network

`--container-network` states the most networking this runner offers: `none` by
default or `bridge`. The job's `network:` field selects what the container gets:

| Job request | Bridge-capable runner | None-only runner |
|---|---|---|
| Unset | bridge | none |
| `none` | none | none |
| `bridge` | bridge | job is not leased |

A bridge request waits for a capable runner rather than silently running without
its required network. A `none` request remains isolated on either runner.

Services require bridge networking and join a private user-defined network with
the job. Their declared names resolve only inside that attempt. Services receive
the job user and resource limits, but no checkout, cache, or secrets.

Networked repository code can reach anything the runner can reach, including the
instance and internal services. Review both workflow changes and image builds
before allowing contributor CI. A no-network job cannot exfiltrate over the
network, but it can still publish declared artifacts or sites.

## Images and image builds

A registry `image:` is used as named. For `image-file:`, the runner receives the
pinned definition and digest, renders a Dockerfile, builds with the configured
runtime, and tags the result by digest. Later jobs reuse that tag.

Concurrent jobs needing the same definition share one build. Waiting jobs keep
their leases alive, and all waiting jobs receive the same build error if it
fails.

Image storage belongs to the runtime, so the runner bounds it by age rather than
by bytes: layers are shared and Vole cannot count what removing one tag would
free. `--image-max-age` (default `168h`; `0` keeps every image) runs the
runtime's own prune at startup and every five minutes. Images older than the age
that no container uses are removed, together with dangling layers; an image a
container is running from never is. A prune pass that races a job resolving or
starting an image gives way to the job.

With `--container-pull never` the runner keeps every tagged image and prunes
dangling layers only, because it may have no network to fetch an evicted image
again. Expiring a `vole/image-file:*` tag costs a rebuild, and the rebuild needs
the runtime's network to fetch the base image. A runtime that cannot prune is
reported once at startup and then left alone; the runner keeps serving.

The image build uses the runtime's default network because it may fetch the base
image and packages; the job's `network:` does not constrain the build. To build
without network access, preload dependencies and configure the runtime host
accordingly.

Image definitions execute code on the runner. Pin base images by digest and
review contributor changes to `.vole/images/` before allowing CI. See the
[image reference](reference/image-reference.md).

## What a job may consume

| Channel | Bound and behavior |
|---|---|
| Logs | 32 MiB per attempt; the runner keeps the beginning and appends a truncation notice |
| Artifacts | At most 32 workflow patterns, 256 files, and 4 GiB per run, checked before upload |
| Job cache | `--cache-size` evicts whole least-recently-written namespaces; active namespaces are deferred |
| Containers | Memory, CPU, PID, and tmpfs flags apply per container, so parallel jobs multiply them |
| Checkout disk | `--disk-reserve` checks free space once per second and stops a job below the reserve |
| Images | `--image-max-age` prunes unused images older than the age (default `168h`; `0` keeps every image); `--container-pull never` keeps tagged images |

PID and tmpfs limits have non-removable defaults because `/tmp` consumes memory
and unbounded process creation can exhaust the host. Set an explicit memory
limit; otherwise the runtime may allow the whole machine. The disk reserve is a
detected threshold, not a hard filesystem quota. Put `--dir` on a dedicated
filesystem when a hard boundary is required.

The runner revalidates repository, commit, ref, path, artifact, environment, and
step fields before acting on a lease. Absolute paths, traversal, malformed commit
ids, and values unsafe for container arguments are rejected even if a server-side
check was bypassed.

## Caching

The runner mounts a job cache at `/cache` but sets no tool-specific variables.
Opt in through the image or job environment:

```yaml
jobs:
  test:
    image: golang:1.27-bookworm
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
mounted into the job.

`--git-cache-size` caps saved checkouts. Near the cap, Vole repacks copies and
removes unreachable objects; when more space is needed, it deletes the least
recently used inactive copy. It never deletes a copy in use or the repository
about to run. A value of `0` disables the size cap.

## Who can run jobs and report results

Grant the runner role per repository:

```sh
vole admin acl set-role demo ci-runner-1 runner
vole admin acl set-role demo ci-runner-2 runner
vole admin acl set-role demo ci-runner-1 reader   # take the trust away
```

Maintainers and admins always count. Results from other accounts are recorded but
do not satisfy required checks unless the account holds the runner role and is
active. The runner role also authorizes the site branch and artifact uploads, so a
job that publishes either needs it. The run page shows whether a result counts.

The runner streams logs and finishes the attempt over the authenticated channel
that leased it. The server checks that the account holds the lease, the record
matches the assigned job, and uploaded artifact pointers exist. It then stores
the attempt and result in `data/instance.db` in one transaction. Tagged release
pointers are written to the `vole` branch separately.

## Logs

Each attempt has one log file under `data/logs/`. The server appends streamed
chunks and supports range requests, so readers do not load the whole file into
memory. Stored step ranges let the web page and CLI select one step.

```text
/<repo>/runs/<id>/log
/<repo>/runs/<id>/log?attempt=N
/<repo>/runs/<id>/log?attempt=N&step=N
```

```sh
vole run logs <id>
vole run logs <id> --attempt 2 --step 1
vole run show <id>
vole run list --state failed --limit 5
```

`run logs` writes log bytes to stdout and errors to stderr, so redirection does
not mix the two. An attempt whose runner disappeared may have no complete log.

Delivered secrets are replaced with `***` while the log is written, including
values split across writes and runner error text. Masking is best effort: it does
not detect transformed values, values shorter than four bytes, or secrets copied
into artifacts and sites.

## Scheduling and the queue

All runners share one queue. Idle runners wait for work, and the instance favors
the repository with the least work in progress. `max_jobs_per_repo` adds a hard
per-repository concurrency cap. The Admin page's **Runners** tab shows connected
slots, active work, and queued jobs.

- Run records live in `data/instance.db`, not the repository's metadata branch.
- A push normally queues work immediately; a 30-second reconciliation compares
  refs with queued tips to recover missed notifications.
- A replacement push cancels queued runs for the old commit and asks an active
  run to stop at its next heartbeat.
- `vole run cancel <id>` asks the runner to stop at its next heartbeat and records
  who requested cancellation.
- A lost lease is requeued. After five attempts, the run fails instead of cycling.
- An attempt that stops before its first step has status `error` and appears as
  **could not run**; a required check waits rather than treating the commit as
  failed.
- A newer event for the same change, issue, or comment cancels that subject's
  queued event runs; a running handler finishes.
- Rerunning a finished run creates another attempt with the same pinned workflow,
  image, and secrets.

Deleting `data/instance.db` loses CI history, queued work, in-flight attempts,
contributor CI allow decisions, accounts, access rules, and stored secrets.
Current refs can be queued again from Git, but only a backup restores finished
history. Back up this database with the rest of the instance.
