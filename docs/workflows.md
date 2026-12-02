# Workflows

A workflow tells Vole when to run jobs and which container steps each job
executes. Store workflows in `.vole/workflows/*.yaml`; Vole validates them before
accepting a push.

Use this guide to add and operate CI. The
[workflow reference](reference/workflow-reference.md) owns every field, default,
limit, and validation rule.

## Add your first workflow

Start from a repository clone. To run the workflow locally, you also need Docker,
rootless Podman, or nerdctl.

### 1. Create `.vole/workflows/verify.yaml`

```yaml
version: 1
name: Verify
on:
  push:
    branches: [main]
jobs:
  test:
    runs-on: [linux]
    image: golang:1.27-bookworm
    network: bridge
    steps:
      - name: test
        run: go test ./...
```

`network: bridge` lets the job download Go modules. A job without it receives the
network its runner offers, which is none by default. `runs-on` is optional; when
present, a runner must have every listed label.

### 2. Validate the file and inspect its triggers

```sh
vole workflow check
vole workflow list
```

For one valid workflow, the check prints:

```text
ok: 1 workflow(s)
```

### 3. Run the job against your working tree

```sh
vole workflow run verify -j test
```

Vole executes the steps in the named image, not directly on your machine. It
mounts your uncommitted files, stops at the first failure, and returns that step's
exit status. Use `--container-runtime podman` to select Podman instead of the
default Docker.

Local runs ignore triggers and `runs-on`, and do not publish artifacts or sites.
Jobs run in declaration order and share the working tree; pushed jobs are
independent and start from clean checkouts. See
[Local execution differences](reference/workflow-reference.md#validation-and-pinning)
and [Run a job locally](#run-a-job-locally).

### 4. Commit and push the workflow

Vole validates it again in pre-receive, queues matching jobs, and records each
job as a separate run.

## Run a job locally

Select all workflows, one workflow, or one job:

```sh
vole workflow run
vole workflow run verify
vole workflow run verify -j test
vole workflow run -j test
```

A local run uses the same image build, job timeout, service, secret, and cache
behavior as a runner. Its default network capability is `bridge`; use
`--container-network none` to reproduce a runner with no network.

The runner mounts a reusable cache at `/cache` but does not choose which tools
use it. Set tool-specific environment variables in the image or job:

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

Use `--no-cache` to empty the cache after each job or `--cache-size` to cap it.
[Caching](runner.md#caching) explains namespaces and eviction.

## React to repository events

The `on:` field selects pushes, tags, changed paths, collaboration events,
schedules, or manual runs:

```yaml
version: 1
on:
  change-request:
    types: [opened, updated, ready]
  issue:
    types: [opened, closed]
  comment:
    types: [created]
  schedule:
    - cron: "0 3 * * 1-5"
  workflow-dispatch:
    inputs:
      environment:
        type: choice
        default: staging
        options: [staging, production]
jobs:
  report:
    image: alpine:3.22
    steps:
      - run: jq . "$VOLE_EVENT_PATH"
```

For non-push events, Vole writes the event to `/run/vole/event.json` and sets
`VOLE_EVENT`, `VOLE_EVENT_ACTION`, and `VOLE_EVENT_PATH`. Read the file as data;
do not interpolate issue or comment text into a shell command.

A change-request event checks out the base branch, not the unapproved head.
Issue, comment, and schedule events use the default branch. A manual run uses
its selected `--ref`. A newer event for the same change, issue, or comment
cancels the queued runs of the event it replaced; a handler that has already
started finishes. See
[Event data available to steps](reference/workflow-reference.md#event-data-available-to-steps)
for the payload fields.

Workflows do not support `${{ }}` expressions or substitution inside `run`.
Declare environment variables, inputs, and secrets explicitly. The
[context and expressions reference](reference/workflow-reference.md#context-and-expressions)
explains the constraint.

### Filter automation by author

Event filters can restrict a coding agent to maintainer requests:

```yaml
on:
  issue:
    types: [opened, assigned]
    assigned-to: [coding-agent]
    author:
      role: maintainer
  comment:
    types: [created]
    mentioned: [coding-agent]
    replied-to: [coding-agent]
    author:
      role: maintainer
```

`author.role: maintainer` admits maintainers and admins. Use `author.name` for a
list of specific accounts. Assignment alone is not an authorization boundary
because the issue author can assign their own issue. Mentions in code samples do
not match. [Event filters](reference/workflow-reference.md#event-filters) defines
all filter combinations.

A job with `acts-as: coding-agent` receives a per-run credential for that bot.
The credential has the bot's repository role and expires with the run. See
[Bot accounts](accounts-and-access.md#bot-accounts) and
[`acts-as`](reference/workflow-reference.md#acts-as).

## Images

Each job uses exactly one registry `image:` or repository `image-file:`. Pin a
registry image by digest when the build must be reproducible:

```yaml
jobs:
  build:
    image: golang:1.27-bookworm@sha256:<digest>
    steps:
      - run: go test ./...
```

For a reusable toolchain, define `.vole/images/go.yaml`:

```yaml
version: 1
from: golang:1.27-bookworm
env:
  CGO_ENABLED: "0"
run:
  - apt-get update && apt-get install -y --no-install-recommends jq
```

Reference it by base name:

```yaml
jobs:
  build:
    image-file: go
    steps:
      - run: go test ./...
```

Vole pins the definition with the queued run. The runner builds it locally and
caches it by digest. Image build commands execute repository code, so review
changes to definitions with the same care as workflow steps. See the
[image reference](reference/image-reference.md) and
[runner image builds](runner.md#images-and-image-builds).

## Network and services

A job can explicitly request `network: bridge` or `network: none`. A runner must
offer bridge networking to lease a bridge job. Services also require bridge
networking:

```yaml
jobs:
  check-database:
    image: postgres:17
    network: bridge
    services:
      db:
        image: postgres:17
        env:
          POSTGRES_PASSWORD: test
          PGDATA: /tmp/pgdata
    steps:
      - run: |
          until pg_isready -h db -U postgres -d postgres; do sleep 1; done
          psql postgres://postgres:test@db:5432/postgres -c 'select 1'
```

The service name is its hostname on a private network for that attempt. Services
have no checkout, cache, or secrets. Vole does not perform health checks, so the
first step must wait until the service accepts connections.

Service containers run as the job's unprivileged user; point writable data such
as `PGDATA` at `/tmp`. See [`services`](reference/workflow-reference.md#services)
for limits and lifecycle.

## Secrets

Maintainers store repository secrets on the instance:

```sh
vole secret set demo DEPLOY_TOKEN
vole secret list demo
```

`secret set` reads the value from standard input. A job receives only the names
it declares:

```yaml
jobs:
  deploy:
    image: alpine:3.22
    secrets: [DEPLOY_TOKEN]
    steps:
      - run: |
          : "${DEPLOY_TOKEN:?DEPLOY_TOKEN is not set}"
          ./deploy.sh
```

A missing value leaves the variable unset and adds a note to the log. The shell
check above makes it required instead. Vole masks delivered values in logs, but
not transformed values or files published as artifacts and sites.

Every account that may run this repository's jobs can read the secrets those jobs
declare. That is the `runner` role, plus maintainers and admins. Allow CI only for
code you would trust with those values. See
[`secrets`](reference/workflow-reference.md#secrets) and
[runner trust](runner.md#the-runners-account).

## Artifacts

Declare files to upload after all steps pass:

```yaml
jobs:
  build:
    image: golang:1.27-bookworm
    steps:
      - run: make dist
    artifacts:
      - path: dist/*
```

A pattern that matches nothing fails the job. Vole also rejects duplicate base
names. Run artifacts remain attached to their run and are separate from release
artifacts. The runner that builds the job needs the `runner` role; `reader` alone
cannot lease a job or upload an artifact. See
[`artifacts`](reference/workflow-reference.md#artifacts).

## Build a release

On an annotated tag workflow, mark artifacts with `release: true`:

```yaml
version: 1
on:
  push:
    tags: ["v*"]
jobs:
  release:
    image: golang:1.27-bookworm
    steps:
      - run: make dist
    artifacts:
      - path: dist/*
        release: true
```

Push an annotated tag with notes:

```sh
git tag -a v1.0.0 -m "First release"
git push origin refs/tags/v1.0.0
```

The run attaches the files to that tag's release. A tag run does not count as a
required branch check. [Releases](releases.md) covers manual attachment and
immutability.

## Publish a website

A job can publish a directory as the repository's site:

```yaml
jobs:
  docs:
    image: alpine:3.22
    steps:
      - run: ./build-site.sh
    pages:
      path: site/
```

Only one job in a workflow can publish the site. Vole refuses to deploy when the
branch has moved beyond the commit the run built, preventing an older build from
rolling the site back. Combined merge-result runs never deploy.

The runner that publishes must hold the `runner` role (maintainers and admins
count implicitly):

```sh
vole admin acl set-role demo ci-runner-1 runner
```

That role, not `reader`, authorizes the push to the instance's `pages_ref` branch.
It grants no other branch. See [Sites](sites.md) and
[`pages`](reference/workflow-reference.md#pages).

## Dispatch and inspect runs

Start a workflow that declares `workflow-dispatch`:

```sh
vole workflow dispatch --workflow .vole/workflows/deploy.yaml \
  --ref main --input environment=production
```

Inspect runs and their logs:

```sh
vole run list --state failed --limit 5
vole run show <run-id>
vole run logs <run-id>
vole run logs <run-id> --attempt 2 --step 1
```

Rerun a finished job or cancel an active one:

```sh
vole run rerun <run-id>
vole run cancel <run-id>
```

A new push cancels queued runs for the commit it replaced and asks a running
one to stop at its next heartbeat: the old commit is no longer what the ref
names, so finishing it would only spend the runner. A disappeared runner's job
is requeued; after five attempts it fails. An attempt that stops before its
first step is **could not run**, not a failure of the commit. [Scheduling and the queue](runner.md#scheduling-and-the-queue)
describes retries and storage.

## Contributor branches

Pushes below `refs/heads/contrib/<account>/` do not run CI automatically. A
maintainer must choose **Allow CI** on the change request for that exact commit.
Every new commit needs another decision.

Allowing CI executes the proposed workflow and image definitions and delivers
any declared repository secrets. Review all three before allowing the run.
Protected branches and contributor branches use separate cache namespaces.

## Next

- [Workflow reference](reference/workflow-reference.md) — every field, trigger,
  default, and limit.
- [Set up a runner](deploy/runner.md) — provide a machine that can lease jobs.
- [Runner reference](runner.md) — isolation, caching, logs, and scheduling.
