# CI

CI should run where the work is, not only where a vendor says it can. Vole sends
jobs over SSH to runners you control: a server, a spare desktop, or a machine in
the next room. The runner executes your steps and reports the result, which is
stored with the repository.

## Add a workflow

Workflows live in `.vole/workflows/*.yaml`. When you push a new workflow, Vole
checks it before accepting the push, so a broken workflow is rejected early.

```yaml
version: 1
on:
  push:
    branches: [main]
jobs:
  build:
    runs-on: [linux, arm64]  # only a runner with both labels takes this job
    steps:
      - name: test
        run: go test ./...
      - name: build
        run: make dist
    artifacts:
      - path: dist/*
    pages:
      path: site/            # publish this directory as the repository's site
```

Triggers work like this:

- `on.push.branches` limits a workflow to certain branches.
- `on.push.tags` limits it to tag pushes.
- A workflow with neither runs on every branch.
- A workflow that names `tags:` runs only on tags.

When a push starts a job, Vole remembers the exact commit and the exact workflow
file. Editing the workflow later does not change a job that is already queued.

## Contributor branches

A push to `refs/heads/contrib/<name>/...` queues no work by itself. Those
branches contain code from outside the project's maintainer group, and running a
workflow executes it on a runner. CI is held until a maintainer or admin opens the
repository page and chooses **Allow CI for this tip** next to the contributor
branch.

The approval is keyed by the exact commit, not by the branch. A new commit or a
force-push is a new decision, so the contributor cannot push once and inherit
approval forever. The approval is stored in the CI queue database, so a
reconciliation or a temporary queue outage does not silently run an unapproved
tip.

Allowing CI queues every workflow that applies to the branch. Workflows with no
`on.push.branches` filter run on every branch, including names with slashes such
as contributor branches.

You can check workflows locally before pushing:

```sh
vole workflow check
vole workflow list
```

## Run a workflow locally

You can run the steps without a server or a runner. From the repository root:

```sh
vole workflow run                 # every job in every workflow
vole workflow run build           # every job in build.yaml
vole workflow run ci -j test      # one job in one workflow
vole workflow run -j test         # the job named test in every workflow
```

A workflow can be named with or without its extension (`ci` or `ci.yaml`). Steps
run in the working tree, in the order the workflow declares them. The command
stops at the first failure and exits with that step's status, so it can wrap a
script. It validates the workflow first, with the same checker a push uses.

A local run is a check of the commands, not a rehearsal of the push. It ignores
`on.push` filters and `runs-on`, and it does not publish artifacts or deploy a
site. It sets `CI=true`, `VOLE_CI=1`, and `VOLE_CI_LOCAL=1`, gives each step its
declared timeout, and reads no standard input. Jobs share your working tree, so
a later job sees files an earlier one wrote; a pushed run starts each job from a
clean checkout.

## Start a runner

Start a runner anywhere it can reach the Vole server:

```sh
vole runner --remote ssh://git@host:2222
vole runner --remote ssh://git@host:2222 --once          # run one job, then exit
```

You can describe the machine and limit which repositories it serves:

```sh
vole runner --remote ssh://git@host:2222 --label linux --label arm64
vole runner --remote ssh://git@host:2222 --repos demo --repos docs
```

- `--label` says what the machine is. A job is sent only to a runner that has
  every label in its `runs-on`. A job with no `runs-on` can run anywhere.
- `--repos` narrows what the account is already allowed to run. It cannot grant
  access to a repository.
- `--dir` chooses where checkouts are kept.

### Run each job in a container

A runner can execute every job's steps in a container built from an image you
choose. The image belongs to the machine, not to the workflow: the workflow still
asks only for labels, and the operator decides what those labels mean.

```sh
vole runner --remote ssh://git@host:2222 \
  --image golang:1.27-bookworm@sha256:... \
  --container-runtime podman \
  --label linux --label go1.27
```

One container is created per job and removed afterward. The workflow's steps run
inside it, but the runner process stays on the host: the SSH key, the trusted Git
cache, and the record push are never exposed to the job. Each job gets a fresh
clone, so a job cannot leave a Git hook or a modified checkout behind for the next
one.

The image is the dependency manifest. It should contain the toolchains and system
packages the builds need, plus `/bin/sh` and a POSIX `sleep` (Vole runs shell steps
and keeps the container alive between them). Pin it by digest; a mutable tag under
the same label silently changes what a build means.

Container defaults are intentionally closed:

- no network (`--container-network none`); add `bridge` only when a build needs it;
- read-only root filesystem, with `/tmp` as a writable tmpfs;
- no capabilities, `no-new-privileges`, and no host mounts except the job tree;
- no Docker socket, SSH agent, or host environment;
- the steps run as the runner user's `uid:gid` by default.

Use `--container-runtime` to choose `docker`, `podman`, or `nerdctl`. The runner
user must be able to talk to that runtime: rootless Podman is preferred, because
membership in the Docker group is effectively root on the host. Do not mount the
host's Docker socket into a job; that would undo the isolation.

`--container-pull` controls whether an image is pulled (`missing`, `always`, or
`never`). `--container-user`, `--container-userns`, `--container-memory`,
`--container-cpus`, and `--container-pids` override the user, namespace mode, and
resource limits. Rootless Podman uses `keep-id` by default so the numeric user can
write the bind-mounted job tree; for rootless Docker, choose a user that matches
the runtime's mapping (container root is the runner user) or use a runtime with
`keep-id`.

Without `--image`, jobs run directly on the runner host, as they did before. That
is useful for a trusted machine, but it is not a sandbox. The run record names the
image and runtime when a container was used, so the run page says what actually
executed.

All runners share one pool. An idle runner waits for work instead of asking
repeatedly, and Vole gives the next job to the repository with the least work in
progress. Set `max_jobs_per_repo` when you need a hard limit per repository.

The `/runners` page shows who is connected, what each runner is building, and how
much work is queued.

## Who can run jobs and report results

A job runs repository code, so Vole uses a runner allowlist for both taking a job
and reporting its result:

```sh
vole admin acl runners demo ci-runner-1                    # replace the list
vole admin acl runners demo --add ci-runner-2              # add one account
vole admin acl runners demo --remove ci-runner-1           # remove one account
vole admin acl runners demo --clear                        # back to admins only
```

Admins always count. For everyone else, a maintainer running CI on their laptop does
not turn a required check green. The result is still recorded, and the run page
says whether it counts.

When a job finishes, the runner uploads its log, writes a record under
`runs/<run id>/<attempt>/`, and pushes the record together with artifact pointers
and any release pointers. Vole checks that the account is allowed, that the record
names that account, and that it describes the job the account was given. The run
page names the account and links to the commit that holds the record.

The runner did the work, so the runner reports the result. The SSH key behind the
push identifies the runner, and `data/audit.log` records the decision.

## Logs

The runner uploads the log before reporting the exit code. Vole does not stream
logs: a log assembled by the server would not be the runner's own record.

```text
/r/<repo>/runs/<id>/log             # latest attempt
/r/<repo>/runs/<id>/log?attempt=N   # a particular retry
```

If a runner is killed, its attempt has no log.

## Artifacts

Use `artifacts:` to list files that a build should publish. Vole expands the
patterns in the checkout after the steps pass, then uploads the files to the same
storage used by LFS and CI logs.

```yaml
artifacts:
  - path: dist/*
```

Artifacts appear on the run page with a download link:

```sh
curl -OJ http://host/r/demo/runs/01M5.../artifacts/tool-linux
sha256sum tool-linux
```

A pattern that matches nothing fails the job. A build that stopped producing the
declared file is exactly what the declaration is meant to catch. If two matches
have the same base name, Vole refuses them so nothing is published under an
unexpected name.

A run artifact belongs to its run. It is not a release artifact. Moving one into a
release is a separate step (`vole release attach`). Run artifacts are kept for as
long as the run exists.

## Build a release in CI

A tag push can build a release. Mark the artifacts `release: true`:

```yaml
version: 1
on:
  push:
    tags: ['v*']
jobs:
  release:
    steps:
      - name: build
        run: make dist
    artifacts:
      - path: dist/*
        release: true
```

```sh
git tag -a v1.0.0 -m "first release"     # needs notes and a tagger
git push origin refs/tags/v1.0.0         # the runner builds and publishes
```

The record on the `vole` branch names the build (`release: v1.0.0 artifacts from
run 01M5...`), so `git log vole` shows which run shipped the files. A lightweight
tag is refused: it has no release notes and no tagger. A tag run never counts as a
branch's required check, even if the tag points at that branch's tip.

See [Releases](releases.md) for the release page and artifact rules.

## Publish a website in CI

`pages:` publishes a directory as the repository's website, using the same rules
as `vole pages deploy`: the branch contains exactly those files, so a page removed
from the build stops being served.

```yaml
pages:
  path: site/
```

The commit names the build (`site: main from run 01M5... (6beaa53)`), so
`git log pages` shows what put that tree there.

Vole refuses the deploy if the run is no longer the newest commit on its branch.
An older build finishing late must not silently roll the site back. The run log
explains why:

```text
this run built f1f415ec but main is at 6beaa530 now; the site was not deployed
```

Only one job per workflow can publish the site. The branch name is set by the
instance (`pages_ref`), not by the workflow.

## How the queue works

- Finished runs are stored as records on the `vole` branch. `data/runs.db` only
  stores work that has not happened yet.
- A push normally reaches the queue in under a second. Every 30 seconds Vole also
  compares each branch and tag with the last tip it queued, so a missed
  notification still produces a run.
- Pushing again cancels queued runs for the commit it replaced. It never cancels a
  run that is already in progress.
- If a runner disappears, its job is requeued. After five attempts the job fails
  instead of cycling forever.
- Deleting `data/runs.db` loses attempts that were in flight. Current branch and
  tag tips are queued again from Git, and `vole admin index rebuild` restores finished
  history from the records on each repository's `vole` branch.
