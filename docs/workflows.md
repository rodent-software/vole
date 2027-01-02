---
mermaid: true
---

# Workflows

Use this page to add the first workflow, run it locally, and choose its events.
The [workflow reference](#workflow-reference) owns every field,
default, limit, and validation rule.

<figure class="doc-figure">
  <div class="mermaid" data-source="flowchart TB; event[&quot;Event&lt;br/&gt;push, tag, issue, schedule, manual&quot;] --&gt; validate[&quot;Validate&lt;br/&gt;workflow and image files&quot;]; validate --&gt; queue[&quot;Queue&lt;br/&gt;one run per job&quot;]; queue --&gt; lease[&quot;Lease&lt;br/&gt;runner with matching labels&quot;]; lease --&gt; execute[&quot;Execute&lt;br/&gt;Paca VM, checkout&quot;]; execute --&gt; outputs[&quot;Run outputs&lt;br/&gt;required check · artifacts&lt;br/&gt;site deployment · release files&quot;]"></div>
  <figcaption>Every matching job is its own run. The event, the pinned workflow, and the runner's result are recorded separately.</figcaption>
</figure>

<figure class="doc-figure">
  <a href="../assets/screenshots/run.webp" target="_blank" rel="noopener"><img src="../assets/screenshots/run.webp" alt="A completed verify workflow run showing the commit, runner environment, each job step, and its result."></a>
  <figcaption>A verify run on Vole's own repository: the exact commit, runner environment, step logs, and result recorded as one run.</figcaption>
</figure>

## Add your first workflow

Start on the `main` branch of a Go module with tests. For another toolchain,
replace the image and test command in the example.

!!! note "Local runs need Paca"
    A local job runs in a Paca VM: a Linux microVM on a Linux host, a Linux or
    Windows HCS guest on a Windows host, or a macOS guest on Apple silicon. The
    image comes from a repository `image-file` Pacafile, which is built on this
    host from installation media or a local base. Vole stores no images. The
    job tree is copied in and back out. A pushed job runs on a runner; see
    [Set up a runner](deploy/linux.md#set-up-a-runner-on-linux).

### 1. Create `.vole/workflows/verify.yaml`

```yaml
version: 1
name: Verify
on:
  push:
    branches: [main]
jobs:
  test:
    guest: linux-amd64
    image-file: go
    network: bridge
    steps:
      - name: test
        run: go test ./...
```

`guest` is the machine this job runs in, as one `<os>-<arch>` slug, and it is
required. `network: bridge` lets the job download Go modules. A job without it
receives the network its runner offers, which is none by default. `runs-on` is
optional and names machine labels such as `gpu`, not the guest; when present, a
runner must have every listed label.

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

Vole executes the steps in a Paca VM built from the named image, not directly on
your machine. It copies your uncommitted files in, stops at the first failure,
and returns that step's exit status. An image-file Pacafile is built in the guest
and reused by a digest of its build-affecting fields.

Local runs skip triggers and `runs-on`, and do not publish artifacts or sites.
A job whose `guest` this machine does not offer is refused before an image is
built; `--guest linux-amd64` names one deliberately. Jobs run in declaration
order and share the working tree; pushed jobs are independent and start from
clean checkouts. See
[Local execution differences](#validation-and-pinning)
and [Run a job locally](#run-a-job-locally).

### 4. Commit, push, and inspect the run

```sh
git add .vole/workflows/verify.yaml
git commit -m "Run tests in CI"
git push origin main
vole run list --limit 5
```

Vole validates the workflow again in pre-receive, queues matching jobs, and
records each job as a separate run. Use `vole run show <run-id>` for steps and
results, or `vole run logs <run-id>` for the log. The runner must offer bridge
networking and the `linux-amd64` guest for this example to start.

## Run a job locally

Select all workflows, one workflow, or one job:

```sh
vole workflow run
vole workflow run verify
vole workflow run verify -j test
vole workflow run -j test
```

A local run uses the same image build, job timeout, secret, and cache behavior as
a runner. Its default network capability is `bridge`; use `--network none` to
reproduce a runner with no network. A job for a guest this machine cannot boot is
refused before an image is built; `--guest <os>-<arch>` overrides that check
deliberately.

The runner mounts a reusable cache at `/cache` but does not choose which tools
use it. Set tool-specific environment variables in the image or job:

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

Use `--no-cache` to empty the cache after each job or `--cache-size` to cap it.
[Caching](runner.md#caching) explains namespaces and eviction.

## React to repository events

The `on:` field selects pushes, tags, changed paths, collaboration events,
workflow-run completions, schedules, or manual runs:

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
  workflow-run:
    workflows: [build]
    types: [succeeded]
jobs:
  report:
    guest: linux-amd64
    image-file: go
    steps:
      - run: cat "$VOLE_EVENT_PATH"
```

For non-push events, Vole writes the event to `/run/vole/event.json` and sets
`VOLE_EVENT`, `VOLE_EVENT_ACTION`, and `VOLE_EVENT_PATH`. Read the file as data;
do not interpolate issue or comment text into a shell command.

A change-request event checks out the base branch, not the unapproved head.
Issue, comment, and schedule events use the default branch. A workflow-run event
runs at the producer's exact commit and ref, so a `from: run` input can only
consume the matching artifact set. A manual run uses its selected `--ref`. By
default, a newer event for the same change, issue, review, or comment retires
older queued runs of the same workflow and trigger; a handler that has already
started finishes. That default is an implicit `policy: latest` concurrency group;
declare `concurrency` with `policy: queue` when every queued event occurrence must
run, including every submitted review. See
[Serialize or supersede runs](#serialize-or-supersede-runs) and
[Event data available to steps](#event-data-available-to-steps)
for the payload fields.

Workflows do not support `${{ }}` expressions or substitution inside `run`.
Declare environment variables, inputs, and secrets explicitly. The
[context and expressions reference](#context-and-expressions)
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
not match. [Event filters](#event-filters) defines
all filter combinations.

A job with `acts-as: coding-agent` receives a per-run credential for that bot.
The credential has the bot's repository role and expires with the run. See
[Bot accounts](accounts-and-access.md#bot-accounts) and
[`acts-as`](#acts-as).

## Common job shapes

Images, secrets, artifacts, releases, and site deployment are common job shapes
rather than first-run steps. Each section below is one worked example.

## Images

Every job uses `image-file:`, naming a PacaFile kept under `.vole/images/`.
Vole stores no images and does not pull prebuilt images from a remote store.
Each definition is complete: it names its `bootstrap` source (a catalog rootfs
archive, Apple restore image, or Windows installation ISO) and builds on the
runner host with Paca. The first job on a runner builds the definition; later
jobs reuse the host-local image until its definition changes or the runner
prunes old images.

```yaml
jobs:
  build:
    guest: linux-amd64
    image-file: go
    steps:
      - run: go test ./...
```

The named PacaFile lives at `.vole/images/go.yaml`:

```yaml
version: v1alpha3
name: go
bootstrap: debian-bookworm-amd64
build:
  shell: /bin/sh -c
  network: nat
  steps:
    - run: apt-get update && apt-get install -y --no-install-recommends golang
image:
  env:
    CGO_ENABLED: "0"
```

A `.vole/images` file is a Pacafile: the schema is Paca's, and Vole adds only the
policy in the [image reference](#image-reference). Vole pins the exact definition
with the queued run. The runner builds it locally with `paca build`, and Paca's
`source.json` records the definition digest. Image build commands execute
repository code, so review changes to definitions with the same care as workflow
steps. See also [runner image builds](runner.md#images-and-image-builds).

## Shared job definitions

A workflow job can use a shared job definition from another repository at an
exact commit or a branch/tag ref. A mutable ref is resolved once, when the job is
queued, and the queued run pins the resolved commit. The shared definition is a
single job template with optional typed inputs and declared secrets. The run
remains a normal run of the calling repository: it uses the caller's event,
concurrency, repository permissions, and secrets, while the defined job executes
the library's pinned steps and `.vole/` files.

The caller names the source in `uses:` and passes literal inputs and explicit
secret mappings:

```yaml
jobs:
  agent:
    # Track the library's main branch; the queued run pins the commit it resolved to.
    uses: lemming/.vole/jobs/agent.yaml@refs/heads/main

  review:
    # Tags are accepted too; annotated tags peel to their commit.
    uses: factory/.vole/jobs/review.yaml@refs/tags/v1.4.0
    with:
      model: deepseek/deepseek-flash
    secrets:
      DEEPSEEK_API_KEY: DEEPSEEK_API_KEY
```

The library repository holds a definition under `.vole/jobs/`:

```yaml
version: 1
name: Review change
description: Review a change request with rodent-reviewer.
inputs:
  model:
    type: string
    default: deepseek/deepseek-flash
secrets:
  DEEPSEEK_API_KEY:
    required: true
job:
  name: Review the change
  guest: linux-amd64
  image-file: agent
  runs-on: linux-kvm
  network: bridge
  timeout: 45m
  acts-as: rodent-reviewer
  secrets: [DEEPSEEK_API_KEY]
  steps:
    - run: bash "$VOLE_LIBRARY_ROOT/.vole/agents/review.sh"
```

`uses:` is
`<repo>/.vole/jobs/<file>.yaml@<ref>` (or `.yml`), where `<ref>` is a
40-character lowercase commit SHA, `refs/heads/<branch>`, `refs/tags/<tag>`, or
a bare branch/tag name. URLs, traversal, subdirectories, `.vole/workflows`
paths, malformed repository names, and short or uppercase SHAs are rejected. A
bare name that exists as both a branch and a tag is ambiguous and fails with a
message asking for `refs/heads/...` or `refs/tags/...`. The server resolves the
requested ref once before queueing, then resolves the job definition, its
`inputs` and `secrets`, its image definition and platform/guest at that exact
commit. Cross-repository `image-file` mappings inside a shared job definition
continue to work; a local `image-file: agent` resolves against the **library
repository at the same pinned commit**, not the caller repository.

Tracking a mutable ref means trusting the library repository's maintainers to
change what runs in your repository on future runs. Full commit SHA pins remain
the recommendation for release- or security-sensitive workflows. A queued or
running job keeps the commit it resolved to even if the branch or tag moves;
a later trigger resolves the new tip.

A shared job definition file accepts only `version`, optional `name` and
`description`, `inputs`, `secrets`, and the required single `job`. Unknown keys,
missing `version` or `job`, `on`, triggers, `jobs`, top-level `concurrency`,
multiple job wrappers and old `on.workflow-call` callable workflow files are
rejected; old callable workflows fail with a message pointing at `.vole/jobs`.
The `job` uses the normal single-job schema and validation, except that it may
not contain a nested `uses:` or `with:`, and may not declare job-level
`concurrency`.

`with:` values are literal typed strings/numbers/booleans with no expressions.
They use the same input schema and limits as `workflow-dispatch`. Defaults fill
omitted inputs, unknown inputs are rejected, and the resolved values reach the
job through the pinned event payload's `inputs` object (read it from
`$VOLE_EVENT_PATH` as data, never shell interpolation).
The event and resolved inputs share the 64 KiB event payload limit. If merging
them would exceed it, the caller job and its `needs:` dependents are skipped
rather than queued, and the landing gate reports them as non-wait gaps. A local
`vole workflow run` of a `uses:` job also writes the event payload with its
resolved inputs, sets `VOLE_EVENT`, `VOLE_EVENT_ACTION`, and `VOLE_EVENT_PATH`,
and fails before running the job when the payload exceeds the same limit.

`secrets:` on a caller job is a mapping of `CALL_SECRET_NAME: SOURCE_SECRET_NAME`.
The shared job definition declares which names exist and whether each is
required, and the caller must map every required name and may not pass an
undeclared one. Only the caller repository's secrets are read: there is no
implicit `inherit`, no library-repository secret lookup, and no shared or
instance secret scope. Values are delivered under the definition's declared
alias name, and records, run pages and `vole run show` display the alias and
source names, never values.

The caller job may contain only optional `name`, `uses`, `with`, `secrets`, and
`acts-as`. Its `acts-as` overrides any default in the shared job definition. It
may not add `steps`, `image-file`, `runs-on`, `needs`, `env`, `concurrency`, or
any other field. After definitions are resolved, the combined workflow still
allows only one job with `pages:` and unique named artifacts, so a defined job
that duplicates a caller job's site publisher or named artifact is rejected.
Multi-job shared definitions, outputs, `needs` between caller and defined jobs,
auto-updating lockfiles, private library sources, shared secret scopes, and
shared policy references are out of scope for v1.

The server materializes the library commit's whole `.vole/` tree read-only for
the job and exposes its absolute path as `$VOLE_LIBRARY_ROOT` (`/opt/vole-library`
on POSIX guests, `C:\vole-library` on Windows guests) and the pinned full commit
SHA as `$VOLE_LIBRARY_COMMIT`. The caller repository stays the normal working
directory (`/workspace` or `C:\workspace`). Executable bits are preserved; the
tree has no git metadata or credentials, and the runner mounts it read-only.
`VOLE_LIBRARY_ROOT` and `VOLE_LIBRARY_COMMIT` are reserved and cannot be
overridden by a workflow's `env:` or `secrets:`. The library tree is capped at 256 files and
1 MiB total, with traversal, control characters, Windows-reserved characters and
device names, trailing dots or spaces, case-variant `.git` metadata, overlong
paths, and paths that collide under ASCII case-insensitive comparison (including
file/directory ancestor collisions) rejected in paths. Library paths are
ASCII-only in v1: each path component may contain only ASCII letters, digits,
`.`, `_`, and `-`; non-ASCII filenames and directories are rejected. Each path
component is limited to 255 bytes and a complete relative path to 240 bytes, so
the materialized guest path stays within Windows' legacy `MAX_PATH` limit. Jobs
that do not use `uses:` do not get `VOLE_LIBRARY_ROOT` or a library share.

**Shared job definition sources must be public in this version.** Server-side
resolution is anonymous and public-only in every queue path, including pushes,
events, dispatch, combined results, **Allow CI**, reconciliation, and the landing
gate. A missing, private, or otherwise inaccessible library source returns the
same non-disclosing error, so resolution cannot probe private repository names.
A resolution failure skips only the affected job and its `needs:` dependents;
unrelated jobs still queue, and the landing gate reports the skipped required job
as a non-wait gap. Errors never include library file contents.

The queued job pins the library repository, definition path, requested ref and
resolved exact commit, definition blob and SHA-256 digest, and the materialized
`.vole/` file list and digest. The runner never re-resolves a ref or fetches the
library, so later commits or moved refs cannot change an already-queued run.
Provenance appears in the attempt record, setup log, run page, and `vole run
show` as `repo/.vole/jobs/file.yaml@commit`, or
`repo/.vole/jobs/file.yaml@refs/heads/main (resolved <commit>)` for a mutable
ref, beside the resolved image and secret provenance. `vole workflow check`, `vole workflow list`, and local
`vole workflow run` resolve `uses:` through the checkout's remote or `--remote`;
outside a clone they fail with an actionable error rather than ignoring `uses:`.

## Network

A job can explicitly request `network: bridge` or `network: none`. A runner must
offer bridge networking to lease a bridge job. On a Linux guest the bridge is
Paca's NAT device; on a macOS guest it is the VM's NAT device.

```yaml
jobs:
  download:
    guest: linux-amd64
    image-file: go
    network: bridge
    steps:
      - run: go mod download
```

`network: none` starts the VM without a network device. A job that says nothing
gets the runner's default, which is `none` unless the runner was started with
`--network bridge`.

### Egress network policy

A networked job can require a host-enforced L3/L4 egress policy. The runner
passes the pinned declaration to Paca as `--policy`, and only leases the job to a
runner that advertises policy support. There are three spellings:

```yaml
jobs:
  download:
    guest: linux-amd64
    image-file: go
    network: bridge
    # Built-in preset: closed is default-deny with no allow rules; open allows
    # by default while still recording every decision.
    policy: closed
    steps:
      - run: go mod download

  mirror:
    guest: linux-amd64
    image-file: go
    network: bridge
    # A file under .vole/policies/mirror.yaml, pinned with the run.
    policy-file: mirror
    steps:
      - run: ./fetch-from-mirror.sh

  model-api:
    guest: linux-amd64
    image-file: go
    # Declaring a policy implies network: bridge; network: none with a policy is
    # refused because there is no network to filter.
    policy:
      version: 1
      default: deny
      rules:
        - id: model-api
          action: allow
          ip: 203.0.113.0/24
          ports: [443]
          protocols: [tcp]
    steps:
      - run: ./call-model.sh
```

`policy:` accepts a preset name (`closed` or `open`), a policy file reference, or
an inline v1 policy mapping. `policy-file:` is the explicit file spelling. A
policy file lives directly under `.vole/policies/` and uses Paca's v1 policy
schema: `version: 1`, `default: allow|deny`, and rules with `action`, `ip` (a
literal IP or CIDR; wildcard/unspecified selectors are rejected), `ports` (a port,
range or list), and `protocols` (`tcp`, `udp`). Every policy file is validated at
push time, and the exact file or inline document is pinned with the queued run.

A runner can add an operator layer with `--policy <preset|file>` (repeatable).
Operator layers apply to every networked job and layer with the job's own
declaration. Paca's merge is monotonic: an explicit `deny` or a `default: deny`
in any layer stays binding, so a repository policy cannot widen an operator's
policy. A job with no policy on a runner with no operator policy keeps the
existing unrestricted NAT behavior.

Policy load or validation errors fail setup before the guest runs rather than
falling back to unrestricted NAT. The setup log names the active layers and
points at the decision log (`paca network log <run>`, backed by `network.jsonl`
in the Paca run directory) without printing policy contents or secret values.

!!! warning "What a policy does and does not restrict"
    Paca policy is a host-enforced **L3/L4 IP/CIDR filter** on destination
    address, port, and protocol. It does **not** inspect DNS names, TLS SNI,
    HTTP hosts, payloads, or request paths, and domain allowlists are not part
    of the model; DNS resolution itself is not an enforcement boundary. It does
    not restrict Paca `--share` or `--publish` (Vole uses shares for the job
    tree, cache, event directory, and secrets file), and it is not a substitute
    for VM isolation. Keep allowed destination IPs/ports explicit and review
    jobs that need network access.

Local `vole workflow run` accepts and enforces the same job declaration and the
same `--policy` operator layers. A policy job needs bridge networking there too;
`--network none` cannot be combined with a policy.

Service containers were removed with the container runtime. A Paca VM has no
sidecar to start one in, so a workflow that still declares `services:` fails
validation instead of queueing a run that cannot start. Start the server in a step
and wait for it there (an embedded database, for example), or build it into the
job's image.

## Repository secrets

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
    guest: linux-amd64
    image-file: go
    secrets: [DEPLOY_TOKEN]
    steps:
      - run: |
          : "${DEPLOY_TOKEN:?DEPLOY_TOKEN is not set}"
          ./deploy.sh
```

A missing value leaves the variable unset and adds a note to the log. The shell
check above makes it required instead. Vole delivers values at
`/tmp/vole-secrets.env` inside the job VM; Linux guests make it `root:root` mode
`0600` before steps start, while macOS and Windows guests make it readable to
processes in the VM. Vole masks delivered values in logs but not transformed
values or files published as artifacts and sites.

!!! warning "Secrets go to anyone who can run the job"
    Every account that may run this repository's jobs can read the secrets those
    jobs declare: the `runner` role, maintainers, and admins. Allow CI only for
    code you would trust with those values. See
    [`secrets`](#secrets) and
    [runner trust](runner.md#register-and-authorize-the-runner).

## Run artifacts

Declare files to upload after all steps pass:

```yaml
jobs:
  build:
    guest: linux-amd64
    image-file: go
    steps:
      - run: make dist
    artifacts:
      - path: dist/*
```

A pattern that matches nothing fails the job. Vole also rejects duplicate base
names. Run artifacts remain attached to their run and are separate from release
artifacts. The runner that builds the job needs the `runner` role; `reader` alone
cannot lease a job or upload an artifact. See
[`artifacts`](#artifacts).

From a clone, `vole run artifacts <run-id> [--format json]` lists the named
artifact sets and unnamed outputs a run published, and
`vole run artifact <run-id> <artifact> --output <dir>` downloads one artifact
into a directory. A workflow-run consumer's job credential may read the
triggering run's artifacts, and other jobs may read artifacts for the commit or
change request they are processing.

## Pass artifacts between jobs

Give an artifact declaration a `name`, and another job can receive that exact set
as a pinned input. A named set is immutable, has a manifest digest, preserves
regular-file paths and executable bits, and stays attached to the producing run:

```yaml
jobs:
  build:
    guest: linux-amd64
    image-file: go
    steps:
      - run: make dist
    artifacts:
      - name: binary-linux-amd64
        path: dist/vole-linux-amd64
      - name: dist
        path: dist

  publish:
    needs: [build]
    guest: linux-amd64
    image-file: release
    inputs:
      - artifact: binary-linux-amd64
        from: build
        path: tools/vole
      - artifact: dist
        from: build
        path: dist
    steps:
      - run: ./tools/vole release dist
```

The dependent job is not leasable until every job in `needs` succeeds, and each
input is resolved to one producer attempt and pinned before the consumer runs. A
single-file artifact is written at the input's `path`; an artifact with several
files is extracted under `path` preserving the manifest's relative paths. Input
destinations must be new paths: a collision with the checkout, a symlink, or
another input fails setup instead of overwriting source files.

Across workflows, attach the consumer to a successful producer with
`on.workflow-run` and use `from: run`:

```yaml
version: 1
on:
  workflow-run:
    workflows: [build]
    jobs: [build]
    types: [succeeded]
jobs:
  publish:
    guest: linux-amd64
    image-file: release
    inputs:
      - artifact: binary-linux-amd64
        from: run
        path: dist/vole-linux-amd64
    steps:
      - run: cat dist/vole-linux-amd64
```

`from: run` reads the artifact from the run that triggered this workflow. Both
sides must be in the same trust namespace, the same repository and the same
commit; a job in the trusted namespace cannot consume an artifact published by a
contributor run. Artifacts are not read from mutable branches or “latest” names.

Inputs and artifact sets use the same 256-file, 4 GiB-per-attempt bounds as run
artifacts. A consumer retry reuses its pins; rerunning the producer creates a new
attempt without changing a consumer that already pinned the old one. Input objects
are GC roots alongside the producer's run artifacts. A local `vole workflow run`
refuses a job that declares inputs because there is no instance-side manifest to
resolve.

## Serialize or supersede runs

A `concurrency` block keeps matching runs from overlapping and decides which
queued or running runs supersede each other. It works at workflow level or on one
job, where the job-level block overrides the workflow block and the implicit
defaults below:

```yaml
concurrency:
  group: [workflow, branch]
  policy: latest
  cancel-in-progress: true
jobs:
  build:
    guest: linux-amd64
    image-file: go
    steps:
      - run: go test ./...

  deploy:
    guest: linux-amd64
    image-file: release
    interruptible: false
    concurrency:
      group: [workflow, literal:production]
      policy: queue
    steps:
      - run: ./deploy
```

`group` is one selector or a list of selectors. Selectors are typed fields, not
expressions:

| Selector | Value |
|---|---|
| `ref` | Full ref, such as `refs/heads/main` or `refs/tags/v1.0.0`. |
| `branch` | Branch name; unavailable to workflows with a tag trigger. |
| `workflow` | Workflow path, such as `.vole/workflows/deploy.yaml`. |
| `job` | Job ID. |
| `trigger` | Trigger kind, such as `push`, `issue`, or `workflow_run`. |
| `entity` | Issue or change-request ID for `issue`, `change-request`, `change-request-review`, and `comment` events. |
| `issue` | Issue ID; only for an `issue` trigger. |
| `change-request` | Change-request ID; only for a `change-request` trigger. |
| `comment` | Comment ID; only for a `comment` trigger. |
| `subject` | Event subject: the issue ID, change-request ID, or `entity:comment` pair. |
| `workflow-run` | Triggering producer run ID; only for `workflow-run` triggers. |
| `literal:<name>` | A static component shared by workflows that write the same name. |

A selector must be available for every trigger declared by the workflow; a
workflow that listens to both `push` and `issue` cannot use `issue` in a
workflow-level group, for example. Put the group on the jobs that need it, or use
`workflow`, `ref`, or a literal selector. The resolved key is pinned on the run
and shown on the run page.

`policy` has two values:

- `queue` (the default) serializes matching runs. A queued run waits while another
  run in the same group is running; independent groups still run in parallel.
- `latest` retires older queued runs in the group when a newer run arrives. With
  `cancel-in-progress: true`, an interruptible running job is also asked to stop;
  the successor still waits until the old attempt releases its lease, so two jobs
  never overlap in the group. Without it, the older running job finishes normally
  and the successor waits.

An explicit block is the complete concurrency statement for the runs it covers:
it replaces the implicit default, and an omitted `policy` still means `queue`.
`policy: queue` retains every distinct queued occurrence and serializes them in
the resolved group. `policy: latest` retires older queued occurrences in the
group, and `cancel-in-progress: true` additionally asks an interruptible running
job in the group to stop. Exact occurrence deduplication is separate from this
policy: queueing the same occurrence again creates no second run and cancels
nothing.

A workflow with no `concurrency` block gets an implicit default by trigger:

- Event runs with a subject (`issue`, `change-request`, `change-request-review`,
  and `comment`) use the group `[subject, trigger, workflow]` with
  `policy: latest` and `cancel-in-progress: false`. A newer event retires older
  queued runs for the same workflow, trigger, and subject; a running handler
  finishes. Another subject, trigger, or workflow is untouched.
- Push runs use the group `[ref, trigger, workflow]` with `policy: latest` and
  `cancel-in-progress: true`. A newer tip cancels older queued runs and asks an
  interruptible running job to stop.
- Schedule, manual dispatch, and `workflow-run` runs have no subject and no
  implicit group, so they never supersede each other unless the workflow declares
  `concurrency` explicitly.

Jobs are interruptible by default. Set `interruptible: false` for a migration or
deployment that must finish once started. A run retired by concurrency
supersession keeps its place in the run history: its page and `vole run show`
name the replacing run. Queued dependents of a superseded run are cancelled with
it.

A workflow-level group locks workflow occurrences: jobs within one occurrence may
run in parallel and never cancel each other. The actions queued by one repository
event are also one batch and never supersede each other under `policy: latest`. A
job-level group applies to the individual jobs that declare it; two jobs naming
the same job-level group serialize unless their `needs` relationship already
orders them.

A local `vole workflow run` executes one job and ignores `concurrency`; the group
is a server-side lease policy.

## Coverage reports

Declare one coverage report beside `artifacts` to have Vole parse it, summarize
it on the run page, and mark covered changed lines on a change request:

```yaml
jobs:
  test:
    guest: linux-amd64
    image-file: go
    steps:
      - run: go test -coverprofile=coverage.out ./...
    coverage:
      path: coverage.out
      format: go-coverprofile
```

The raw report is uploaded through the same object transfer as artifacts and
stays downloadable from the run page. The server parses it into line coverage;
a report it cannot parse is recorded beside the run without changing the test
result. Changed-line coverage uses the reports attached to the commit under
review and unions their covered lines. Thresholds are a step concern in v1: fail
the step with your tool's own coverage check when a limit must block a merge.

## Build a release

On an annotated tag workflow, mark artifacts with `release: true`:

```yaml
version: 1
on:
  push:
    tags: ["v*"]
jobs:
  release:
    guest: linux-amd64
    image-file: go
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
channel freezing.

## Publish a website

A job can publish a directory as the repository's site:

```yaml
jobs:
  docs:
    guest: linux-amd64
    image-file: go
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
[`pages`](#pages).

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
first step is **could not run**, not a failure of the commit; the run page's
**Set up runner** step holds the runner's own output and how long the machine
took before the workflow's first step. [Scheduling and the queue](runner.md#scheduling-and-the-queue)
describes retries and storage.

## Contributor branches

!!! warning "Contributor CI runs unreviewed code"
    Pushes below `refs/heads/contrib/<account>/` do not run CI automatically. A
    maintainer must choose **Allow CI** on the change request for that exact
    commit, and every new commit needs another decision.

    Allowing CI executes the proposed workflow, shared job definition and image
    definitions and delivers any declared repository secrets. Review all of them
    before allowing the run.
    Protected branches and contributor branches use separate cache namespaces.

## Workflow reference

This section lists every field Vole accepts in `.vole/workflows/*.yaml`, with
its defaults and limits. A `.vole/images` file is a Pacafile; see
[Image reference](#image-reference) for where it lives and what Vole requires.

Unknown keys are rejected. A workflow is validated when it is pushed and again by
`vole workflow check`, so a typo fails before a job is queued.

### File location and limits

| Item | Value |
|---|---|
| Location | Directly under `.vole/workflows/`; subdirectories are rejected |
| Extension | `.yaml` or `.yml` |
| Maximum file size | 256 KiB |
| Schema version | `1` |
| Maximum jobs per workflow | 50 |
| Maximum steps per job | 100 |
| Maximum artifact declarations per job | 32 |
| Maximum artifact files per run | 256 |
| Maximum artifact bytes per run | 4 GiB |
| Maximum `needs` per job | 20 |
| Maximum `inputs` per job | 32 |
| Maximum workflow-run workflow/job filters | 20 per list |
| Maximum concurrency selectors per block | 8 |
| Maximum concurrency literal name | 128 bytes |
| Maximum resolved concurrency group key | 1024 bytes |
| Maximum coverage report | 32 MiB, one declared report per job |
| Maximum attempt log | 32 MiB (then truncated with a note) |
| Maximum `runs-on` labels per job | 8 |
| Maximum step command size | 64 KiB |
| Maximum secret value | 128 KiB (`NAME=value`, the kernel's environment limit) |
| Maximum secret name | 64 bytes |
| Maximum display name | 80 bytes |
| Maximum description | 500 bytes |
| Maximum path filters | 20 per list |
| Maximum accounts per event filter | 10 per list |
| Maximum mentions read from one body | 32 |
| Maximum schedules | 5 |
| Maximum manual inputs | 10 |
| Maximum shared job definition inputs | 10 (same schema and limits as manual inputs) |
| Maximum shared job definition secrets | 20 |
| Maximum library files | 256 |
| Maximum library bytes | 1 MiB total |
| Maximum library path component | 255 bytes |
| Maximum library relative path | 240 bytes |
| Maximum event payload | 64 KiB |
| Default step timeout | 10 minutes, when the job has no budget |
| Maximum step timeout | 4 hours |
| Maximum job timeout | 4 hours |

### Top-level fields

| Field | Type | Required | Default | Meaning |
|---|---|---|---|---|
| `version` | integer | yes | — | Schema version. Must be `1`. |
| `name` | string | no | the workflow file's base name | Display name on the run page. |
| `description` | string | no | none | One-line summary of what the workflow is for. |
| `on` | mapping | no | — | Trigger configuration. |
| `on.push.branches` | list of strings | no | `["*"]` for a workflow with no other trigger | Branch patterns that trigger the workflow. |
| `on.push.tags` | list of strings | no | none | Tag patterns that trigger the workflow. |
| `on.push.paths` | list of strings | no | none | Path patterns a push must touch. |
| `on.push.paths-ignore` | list of strings | no | none | Path patterns a push must not change. |
| `on.change-request` | mapping or empty | no | none | Change-request actions that trigger the workflow. |
| `on.change-request-review` | mapping or empty | no | none | Submitted review actions that trigger the workflow. |
| `on.issue` | mapping or empty | no | none | Issue actions that trigger the workflow. |
| `on.comment` | mapping or empty | no | none | Comment actions that trigger the workflow. |
| `on.change-request.mentioned` | string or list | no | none | Body must mention one of these accounts. |
| `on.change-request.author` | mapping, string or list | no | none | Sender name allowlist and/or minimum role. |
| `on.change-request-review.states` | string or list | no | none | Review decision is one of `commented`, `changes_requested`, `approved`, or `dismissed`. |
| `on.change-request-review.author` | mapping, string or list | no | none | Reviewer name allowlist and/or minimum role. |
| `on.issue.mentioned` | string or list | no | none | Body must mention one of these accounts. |
| `on.issue.assigned-to` | string or list | no | none | This event must assign one of these accounts. |
| `on.issue.author` | mapping, string or list | no | none | Sender name allowlist and/or minimum role. |
| `on.comment.mentioned` | string or list | no | none | Body must mention one of these accounts. |
| `on.comment.replied-to` | string or list | no | none | Parent comment must be by one of these accounts; never a reply to the same author. |
| `on.comment.include-self` | boolean | no | `false` | Let a comment mention its own author. Self-replies remain excluded. |
| `on.comment.author` | mapping, string or list | no | none | Sender name allowlist and/or minimum role. |
| `on.workflow-run` | mapping or empty | no | none | A job run result that triggers this workflow. |
| `on.workflow-run.types` | list of strings | no | `[succeeded]` | `succeeded`, `failed`, or `canceled`. |
| `on.workflow-run.workflows` | list of strings | no | any | Workflow path, file name, stem, or display name. |
| `on.workflow-run.jobs` | list of strings | no | any | Producer job IDs. |
| `on.workflow-run.branches` | list of strings | no | any | Producer branch patterns; supports leading `!` exclusion and the same glob rules as `on.push.branches`. |
| `on.schedule` | list of mappings | no | none | Cron schedules, in UTC. |
| `on.workflow-dispatch` | mapping or empty | no | none | A manual run, optionally with typed inputs. |
| `concurrency` | mapping | no | implicit per trigger | Default concurrency group for every job in the workflow. An explicit block overrides the implicit event and push defaults described in [Serialize or supersede runs](#serialize-or-supersede-runs). |
| `concurrency.group` | string or list of strings | yes | — | Typed selectors or `literal:<name>` that identify the group. |
| `concurrency.policy` | `queue` or `latest` | no | `queue` | Serialize and retain every queued occurrence, or let the newest run retire older queued work in the group. |
| `concurrency.cancel-in-progress` | boolean | no | `false` | With `policy: latest`, ask an interruptible running job to stop. |
| `jobs` | mapping | yes | — | One or more jobs, keyed by job ID. |

#### `version`

The only supported value is `1`:

```yaml
version: 1
```

#### Workflow `name`

A display name for the workflow. The file path stays the identity — it is what a
run records and what `vole workflow run` selects — while `name` is what a reader
sees on a run page:

```yaml
name: Verify main
```

When `name` is absent or empty, the workflow is shown by its file's base name, so
`.vole/workflows/verify.yaml` is shown as `verify`.

The name is trimmed and must be one line of text, at most 80 bytes. It is display
metadata; two workflows may share a name.

#### Workflow `description`

A one-line summary of what the workflow is for, shown under its name on each
run page:

```yaml
description: Build, test and lint every push to main.
```

The description is trimmed and must be one line of text, at most 500 bytes. It is
optional; an absent description shows nothing.

#### `on.push.branches`

A list of branch patterns. The default depends on what else is present:

- A workflow with no `on` trigger at all is an ordinary push ci and runs on every
  branch.
- `branches` present: only matching branches trigger it.
- `tags` present without `branches`: the workflow runs only on matching tags.
- A workflow with only event triggers (`change_request`, `issue`, `comment`,
  `schedule`, `workflow_dispatch`) does not run on a branch push.
- `push:` with neither `branches` nor `tags` runs on every branch.

Patterns use `path.Match` semantics with one special case: a lone `*` matches every
branch, including names containing `/`. Other patterns keep the one-segment rule,
so `release/*` does not match `release/1.0/hotfix`.

Patterns may contain letters, digits, `*`, `?`, `[`, `]`, `!`, `.`, `_`, `/` and
`-`. Empty patterns and patterns containing `..` are rejected.

A leading `!` excludes what an earlier pattern included. The last matching pattern
wins, so `["*", "!main"]` runs everywhere except `main`:

```yaml
on:
  push:
    branches: [main, "release/*"]
```

```yaml
on:
  push:
    branches: ["*", "!main"]
```

An explicitly empty list means no branches trigger the workflow.

#### `on.push.tags`

A list of tag patterns. Tags have no default: a workflow runs on a tag only when
`tags:` is present and the tag matches.

```yaml
on:
  push:
    tags: ["v*"]
```

Patterns follow the same rules as branch patterns, including `!` exclusion. A
workflow with `tags` and no `branches` runs on tags only. A workflow with both runs
on matching branches and matching tags.

#### `on.push.paths`

A push runs only when at least one changed path matches one of these patterns.
Patterns are relative to the repository root. `*` stays inside one path segment;
`**` spans zero or more segments, so `docs/**` covers `docs/` and everything under
it. At most 20 patterns may be declared.

```yaml
on:
  push:
    paths: ["src/**", "cmd/**", "go.mod"]
```

An empty pattern, an absolute path, or a pattern containing `..` is rejected. A
push that changes no files does not match a workflow with a path filter.

#### `on.push.paths-ignore`

Paths that do not trigger the workflow. An ignored path is removed before the
allow list is consulted, so an ignored file cannot make a workflow run:

```yaml
on:
  push:
    paths-ignore: ["docs/**", "**/*.md"]
```

`paths` and `paths-ignore` may be combined. When every changed path is ignored,
nothing runs. Both filters are evaluated against the range the push changed; a new
branch or tag has no previous tree, so every file counts as changed.

#### `on.change-request`

Runs when a change request changes. The run is checked out at the request's base
branch tip, not at the proposed head: an event run must not be a way to execute an
unapproved contributor commit. The proposed head and the changed files are in the
event payload.

```yaml
on:
  change-request:
    types: [opened, updated, ready]
```

| Action | Meaning |
|---|---|
| `opened` | A request was created. |
| `updated` | Its head, base, title, description, or followed branch changed. |
| `ready` | The required approvals for the exact base and head were reached. |
| `conflicted` | The current base and head do not merge cleanly. The payload names the conflicting paths. |
| `closed` | It was closed without landing. |
| `merged` | It landed. |

The default is `[opened, updated, ready]`. An empty value means the default:
`change-request:` and `change-request: {}` are the same.

#### `on.change-request-review`

Runs once when a review is submitted on a change request. The submission is one
metadata commit containing the review record and any inline review comments written
with it. The run is checked out at the request's base branch tip, and the payload
names the reviewed head.

```yaml
on:
  change-request-review:
    types: [submitted]
    states: [changes_requested]
    author:
      name: [rodent-reviewer]
```

Actions are `submitted`, which is also the default. An empty value means the
default. Use `states` to react only to a decision, such as `changes_requested`.

#### `on.issue`

Runs when an issue changes, at the default branch tip.

```yaml
on:
  issue:
    types: [opened, closed]
```

Actions are `opened`, `edited`, `assigned`, `closed`, and `reopened`. The default is `[opened]`.
An empty value means the default. `assigned` is queued when an edit adds an
assignee. An issue opened with an assignee already set queues `opened`, and its
`assignees_added` list makes that an assignment for `assigned-to`.

#### `on.comment`

Runs when a comment on an issue or a change request is created, edited, or deleted.
The payload names the comment and the issue or change request it belongs to.

```yaml
on:
  comment:
    types: [created]
```

Actions are `created`, `edited`, and `deleted`. The default is `[created]`. An
empty value means the default.

#### Event filters

`on.change-request`, `on.change-request-review`, `on.issue`, and `on.comment`
accept filter fields beside `types`. They select within the event's action list;
they do not change which actions the trigger has to declare.

```yaml
on:
  issue:
    types: [opened, assigned]
    assigned-to: [coding-agent]
  comment:
    types: [created]
    mentioned: [coding-agent]
    replied-to: [coding-agent]
    author:
      name: [keenan]
      role: maintainer
```

| Field | Availability | Meaning |
|---|---|---|
| `mentioned` | change request, issue, comment | The event body names one of these accounts. |
| `replied-to` | comment | The comment answers a comment written by one of these accounts, but never its own author. |
| `assigned-to` | issue | This event added one of these accounts as an assignee, including assignees set when the issue was opened. |
| `include-self` | comment | Let a comment mention its own author; `mentioned` otherwise ignores self-addresses and self-replies never match. |
| `states` | change-request review | The review decision is one of `commented`, `changes_requested`, `approved`, or `dismissed`. |
| `author.name` | change request, change-request review, issue, comment | The account that caused the event is one of these. |
| `author.role` | change request, change-request review, issue, comment | The account that caused the event holds at least this repository role. |

The account filters (`mentioned`, `replied-to`, `assigned-to`, and `author.name`)
take one account or a list of accounts, at most 10. Names follow the account-name
rule: 2–32 characters, lowercase letters, digits, `-` and `_`. A leading `@` is
accepted and removed. An explicitly empty list is rejected because a filter that
can never match has no visible symptom.

`author` may also be written as one account or a list, which is shorthand for
`author.name`:

```yaml
author: keenan
author: [keenan, wilbur]
```

`author.name`, `author.role`, and `assigned-to` must match when present.
`mentioned` and `replied-to` are alternatives: a comment qualifies if it
mentions an account or answers an account, so a workflow that should run for
either can declare both. By default a comment is
never treated as addressed to its own author, which keeps an agent's reply from
waking itself. A single-account agent
that emits an explicit handoff mention can opt in with `include-self: true`.
`include-self` applies only to `mentioned`: a reply to a comment written by the
same account never matches, even with `include-self`, so an agent replying on its
own review threads cannot trigger itself. Use an explicit mention for a
single-account handoff.

`author.role` is the ACL filter. Its value is one role — `reader`, `contributor`,
`runner`, `maintainer`, or `admin` — and it means "at least this role" for the
effective repository role of the account that caused the event. A `runner` filter
admits runners, maintainers, and admins and refuses contributors and readers.
`none` is rejected because it would filter nothing. Use it when the rule is a
capability rather than a list of names:

```yaml
on:
  comment:
    types: [created]
    mentioned: [coding-agent]
    author:
      role: maintainer
```

The role is resolved when the event is queued, from the repository's access rules
and the instance-wide role attached to them. Changing the rules later does not
change a run that is already queued.

`author.role` is a policy gate on the recorded sender, not a substitute for
authentication. Contributors reach the metadata branch through the browser, which
records their session account, and writing that branch directly already requires
the `maintainer` role. A role above `maintainer` is therefore not protection
against a malicious maintainer with direct push access.

The mention syntax is `@name`. Mentions inside inline code or a fenced code block
are ignored, as is the `@` in an email address or a URL. A body contributes at
most 32 distinct mentions to the event.

A filter is evaluated when the event is queued. `author` names the person whose
write caused the event: the comment author, the issue author or editor, or the
maintainer who assigned the issue.

#### `on.workflow-run`

Runs when another job in the same repository finishes with one of the declared
results. The consumer is queued at the producer's exact commit, ref, branch or
tag, so it sees the same code and can resolve `from: run` inputs.

```yaml
on:
  workflow-run:
    workflows: [build]
    jobs: [build]
    types: [succeeded]
    branches: ["*", "!main"]
```

`workflows` accepts a workflow path, base file name, stem, or display name;
`jobs` selects producer job IDs. `branches` matches the producer run's branch
using the same glob and leading `!` exclusion rules as
[`on.push.branches`](#on-push-branches); `["*", "!main"]` matches every branch
except `main`. The last matching pattern wins, a positive include pattern is
required (`["!main"]` alone matches nothing), an omitted `branches` filter
matches every producer, and an explicit empty list matches no branch.
Tag-triggered producers have no branch and do not match a `branches` filter.
`types` accepts `succeeded` (the default), `failed`, and `canceled`. A consumer
with an input from `run` needs a `succeeded` producer or setup fails because
there is no artifact to pin. The
trigger payload includes `run_id`, `workflow`, `workflow_name`, `job`, and
`run_status` alongside the usual repository/ref/commit fields, plus `run_url`
and `log_url` for the producer's page and log, `run_attempt`, `run_exit_code`,
`failure` and `failure_message` for a setup failure, and `failed_step` (with
`number`, `name`, and `exit_code`) when a workflow step failed. A consumer job
with `acts-as:` can download the producer's full log with
`vole run logs "$(jq -r .run_id "$VOLE_EVENT_PATH")"`; its credential is scoped
to that triggering run.

Combined-result runs on a candidate ref also fire workflow-run triggers, with the
same `types`, `workflows`, `jobs`, and `branches` filters; their branch is the
base branch. A failed or canceled combined
result wakes a trigger that asks for that result. A successful combined result
fires only when `types` explicitly lists `succeeded`; omitting `types` or writing
an empty list still defaults ordinary runs to `succeeded`, but does not opt in to
combined-result success. For a combined result the payload adds `candidate_ref`
and `candidate_commit`, `base_sha` (the base tip that was merged), `head_sha` (the
reviewed head), and a `change_request` object with `id`, `base`, `head`,
`head_ref`, and the request's display fields. `ref` and `commit` are the
candidate ref and merge commit, and `branch` is the base branch. The consumer
runs at the candidate commit and ref. A run that was itself started by a
workflow-run trigger on a candidate ref does not fire workflow-run triggers, so a
repair workflow's own result cannot loop back into the same trigger.

#### `on.schedule`

Cron schedules in UTC. A schedule queues the workflow at the default branch tip.
The field syntax is five fields — minute, hour, day of month, month, day of week —
with `*`, lists, ranges, and a step on `*` or a range. Names and `@shorthands` are
not accepted.

```yaml
on:
  schedule:
    - cron: "0 3 * * 1-5"
```

At most 5 schedules may be declared. The run is queued once per matching minute;
a server that was not running for a slot does not replay it later.

#### `on.workflow-dispatch`

Marks a workflow as runnable by hand. The CLI has `vole workflow dispatch`.

```yaml
on:
  workflow-dispatch:
    inputs:
      environment:
        description: Where to deploy
        type: choice
        required: true
        default: staging
        options: [staging, production]
      dry-run:
        type: boolean
        default: "true"
```

| Input field | Meaning |
|---|---|
| `description` | One line shown beside the field. |
| `type` | `string`, `boolean`, `number`, or `choice`. Default `string`. |
| `required` | The run is refused when the input has no value and no default. |
| `default` | Value used when the input is omitted. |
| `options` | The allowed values for `choice`. |

At most 10 inputs may be declared. A value must be one line and at most 4 KiB.
`choice` inputs need at least one option, and the default must be one of them.
A manual run is available to maintainers and instance admins, and the selected
branch must exist.

#### Shared job definition files

A shared job definition lives directly under `.vole/jobs/<name>.yaml` (or `.yml`)
in a library repository. Its root accepts only `version`, optional `name` and
`description`, `inputs`, `secrets`, and required `job`:

```yaml
version: 1
name: Review change
description: Review a change request with rodent-reviewer.
inputs:
  model:
    description: Model identifier
    type: string
    default: deepseek/deepseek-flash
secrets:
  DEEPSEEK_API_KEY:
    required: true
  OPTIONAL_TOKEN:
    required: false
job:
  guest: linux-amd64
  image-file: agent
  secrets: [DEEPSEEK_API_KEY]
  steps:
    - run: bash "$VOLE_LIBRARY_ROOT/.vole/agents/review.sh"
```

`inputs` uses the same fields, types, defaults, limits and validation as
`on.workflow-dispatch.inputs`. `secrets` declares secret names with optional
`required` flags; every secret the job names under `secrets:` must be declared
here, and callers may map only declared names and must supply every required one.
`job` uses the single-job schema below, except that nested `uses:`/`with:` and
job-level `concurrency` are rejected. The root rejects unknown keys, missing
`version`/`job`, `on`, triggers, `jobs`, top-level `concurrency`, multiple job
wrappers, and old `on.workflow-call` callable workflow files. See
[Shared job definitions](#shared-job-definitions).

#### Event data available to steps

Every run has a `trigger_kind` (`push`, `change_request`,
`change_request_review`, `issue`, `comment`, `workflow_run`, `schedule`, or
`workflow_dispatch`) and an action. A run started
by a non-push trigger also gets three variables:

| Variable | Value |
|---|---|
| `VOLE_EVENT` | The trigger kind, such as `comment`. |
| `VOLE_EVENT_ACTION` | The action, such as `created`. |
| `VOLE_EVENT_PATH` | Path to a JSON file, `/run/vole/event.json`. |

The JSON is pinned when the run is queued. It is data: read it with `jq` or a
program, never by interpolating it into a shell command. Common fields are
`event`, `action`, `repository`, `ref`, `branch`, `commit`, `sender`, and for a
change request `base_sha`, `head_sha`, and `changed_files`; a `conflicted` event
also carries `conflicts`, the paths that do not merge cleanly. A review event
adds a `review` object with `id`, `author`, `state`, `head`, `created`, `summary`,
`comment_ids`, and `reply_ids`. A comment on a change request carries those same
three review fields. The entity is under `issue`, `change_request`, `review`, or
`comment`; a manual run puts its resolved values
under `inputs`. A workflow-run event adds `run_id`, `workflow`, `workflow_name`,
`job`, `run_status`, `run_url`, `log_url`, `run_attempt`, `run_exit_code`,
`failure`, `failure_message`, and `failed_step` (`number`, `name`, `exit_code`).
`log_url` names the producer's log page; a consumer that acts as a bot can fetch
the same bytes with `vole run logs <run_id>`. When that producer is a combined
result, `candidate_ref`,
`candidate_commit`, `base_sha` (base tip), `head_sha` (reviewed head), and a
`change_request` object identify the change the candidate tested. An issue or
change request carries `mentions` in its
entity. An issue also carries `assignees_added` and `assignees_removed`. A comment
carries `mentions`, `reply_to_author`, `reply_to`, and `kind` (`comment` or
review comment). A `uses:` job merges its
resolved `with` values and job-definition defaults into `inputs` while keeping
the caller's event fields. Long bodies are clipped at 16 KiB and the payload
marks that with `body_truncated`.

These variables are set by the runner and cannot be replaced by a workflow's
`env:`, the same rule as `CI` and `HOME`.

#### `concurrency`

Sets a default concurrency group for every job. A job-level `concurrency` block
replaces it for that job, and an explicit block replaces the implicit event or
push default. See
[Serialize or supersede runs](#serialize-or-supersede-runs) for selectors and
cancellation semantics. `cancel-in-progress: true` is only valid with
`policy: latest`.

#### `jobs`

A mapping of job IDs to job definitions. Job IDs must match:

```text
^[a-z][a-z0-9_-]{0,31}$
```

That is 1–32 characters: lowercase letters, digits, `_` and `-`, starting with a
letter. At least one job is required.

A workflow has no matrix. Jobs are independent unless an `needs` entry names
another job in the same workflow; a dependent job waits for its producer and can
receive that producer's named artifact with `inputs`. For the same steps on
several machines, declare one job per guest and share the common fields with a
YAML anchor and merge key:

```yaml
jobs:
  paca-linux-amd64: &paca
    guest: linux-amd64
    image-file: paca-linux-amd64
    steps:
      - run: go test ./...

  paca-linux-arm64:
    <<: *paca
    guest: linux-arm64
    image-file: paca-linux-arm64

  paca-macos-arm64:
    <<: *paca
    guest: macos-arm64
    image-file: paca-macos-arm64
```

Each expanded job is ordinary: its own name, required check, runner lease, and
local `--job` selection.

### Job fields

| Field | Type | Required | Default | Meaning |
|---|---|---|---|---|
| `name` | string | no | the job ID | Display name on the run page. |
| `description` | string | no | none | One-line summary of what the job does. |
| `uses` | string | uses only | — | Pin a shared job definition in another repository: `<repo>/.vole/jobs/<file>.yaml@<commit-or-ref>`, where the ref may be a 40-char SHA, `refs/heads/<branch>`, `refs/tags/<tag>`, or a bare name. May not be combined with the other job fields except `name`, `with`, `secrets`, and `acts-as`. |
| `with` | mapping | no | none | Literal input values for a `uses:` job; validated against the shared job definition's `inputs`. |
| `image-file` | string or mapping | yes* | — | Name of a self-contained PacaFile under `.vole/images/`, or `{repo, path, ref}` naming one in another repository at a commit or branch/tag ref. Inside a shared job definition a local name resolves in the library repository at the pinned commit. |
| `guest` | string | yes* | — | Guest the job runs in, as `<os>-<arch>`: `linux-amd64`, `linux-arm64`, `macos-arm64`, or `windows-amd64`. |
| `runs-on` | string or list of strings | no | any runner of the right guest | Machine or pool labels the job requires, such as `gpu`. |
| `network` | `none` or `bridge` | no | the runner's setting | Whether the job's VM has a network. |
| `policy` | preset, file, or v1 policy mapping | no | none | Host-enforced L3/L4 egress policy; implies `network: bridge` and requires a policy-capable runner. |
| `policy-file` | string | no | none | A policy file directly under `.vole/policies/`, pinned with the run. |
| `secrets` | string, list, or mapping | no | none | Repository secrets the job reads by name; on a `uses:` caller job, an `ALIAS: SOURCE_SECRET_NAME` mapping for the shared job definition's declared secrets. Each name is also the variable a step finds it in. |
| `acts-as` | account name | no | none | A bot account the job acts as, with a credential for that run. |
| `env` | mapping | no | none | Environment every step of the job runs with. |
| `timeout` | duration string | no | none | Wall clock the job's steps share. |
| `retry` | mapping | no | none | Bounded automatic retries for failed attempts and backoff. |
| `needs` | string or list of strings | no | none | Jobs in this workflow that must succeed first. |
| `inputs` | list | no | none | Named artifact sets materialized before the first step. |
| `concurrency` | mapping | no | the workflow's block | Job-level concurrency selectors and policy. |
| `interruptible` | boolean | no | `true` | Whether a newer run may stop this job while it is running. |
| `steps` | list | yes* | — | Commands the job runs. At least one is required on a normal job or inside a shared job definition; a caller job uses `uses:` instead. |
| `artifacts` | list | no | none | Files the job publishes; a `name` makes a handoff artifact set. |
| `coverage` | mapping | no | none | Coverage report the job publishes and Vole parses. |
| `pages` | mapping | no | none | Directory published as the repository's website. |

`image-file` is required on an ordinary job and inside a shared job definition; a
caller job with `uses:` takes its environment from the defined job. The old
`image:` field is removed: a workflow that still declares it fails validation
with a message to define the image in a PacaFile under `.vole/images/`.

#### Job `name`

A display name for the job, shown on the run page in place of the job ID:

```yaml
jobs:
  test:
    name: Unit tests
```

When `name` is absent or empty, the job is shown by its ID. The ID stays the key
that a run, a lease and `vole workflow run --job` use.

The name is trimmed and must be one line of text, at most 80 bytes.

#### Job `description`

An optional one-line summary of what the job does:

```yaml
jobs:
  test:
    name: Unit tests
    description: Runs the Go tests against the pinned toolchain.
```

The description is trimmed and must be one line of text, at most 500 bytes.

#### `uses`

Uses one shared job definition in another repository at an exact commit or a
branch/tag ref:

```yaml
jobs:
  agent:
    uses: factory/.vole/jobs/agent.yaml@refs/heads/main
  review:
    uses: factory/.vole/jobs/review.yaml@0123456789abcdef0123456789abcdef01234567
```

The value is one string of the form
`<repo>/.vole/jobs/<file>.yaml@<ref>` (or `.yml`). The ref may be a
40-character lowercase commit SHA, `refs/heads/<branch>`, `refs/tags/<tag>`, or
a bare branch/tag name. Short and uppercase SHAs, URLs, traversal,
subdirectories, `.vole/workflows` paths, and malformed repository names are
rejected. Mutable refs resolve once at queue time and the run pins the commit. A
caller job may declare
only optional `name`, `uses`, `with`, `secrets`, and `acts-as`; any other key is
an error, and the caller's `acts-as` overrides a default in the shared job
definition.
A shared job definition v1 defines exactly one job, so there are no multi-job
definitions, outputs, or caller-to-definition `needs`. See
[Shared job definitions](#shared-job-definitions).

#### `with`

Literal input values passed to a `uses:` job:

```yaml
jobs:
  review:
    uses: factory/.vole/jobs/review.yaml@0123456789abcdef0123456789abcdef01234567
    with:
      model: deepseek/deepseek-flash
      dry-run: false
```

Input names, types, defaults, required rules, and limits are those declared by
the shared job definition's `inputs`. Unknown inputs, missing required inputs,
wrong types, nested mappings/lists, and multi-line or oversized values are
rejected at resolution (`vole workflow check` and queue time). Values are
exposed as data under `inputs` in the event payload, never interpolated into the
step script.

#### `image-file`

The name of a PacaFile under `.vole/images/` in the same repository:

```yaml
jobs:
  build:
    guest: linux-amd64
    image-file: go
```

`image-file: go` resolves `.vole/images/go.yaml`. The `.yaml` or `.yml` extension
is optional in the reference; `image-file: go.yaml` is also accepted.

Names are 1–64 characters: lowercase letters, digits, `.`, `_` and `-`, starting
with a letter or digit. A definition must live directly under `.vole/images/`, not
in a subdirectory. Two files for the same name (`go.yaml` and `go.yml`) are
rejected as ambiguous.

A job can instead name another repository's image definition at a commit or a
branch/tag ref, so repositories can share images such as a factory agent image
without copying the PacaFile:

```yaml
jobs:
  agent:
    guest: linux-amd64
    image-file:
      repo: factory
      path: .vole/images/agent.yaml
      ref: refs/heads/main
    steps:
      - run: vole issue list
```

The mapping has exactly three keys:

- `repo` is a repository name on the instance, not a URL or a path. Path
  separators, traversal and characters a repository name cannot contain are
  rejected.
- `path` is a flat `.yaml` or `.yml` file directly under `.vole/images/` in the
  source repository. Traversal, subdirectories, and non-image paths are rejected.
- `ref` is a full-length lowercase commit SHA (40 hex characters),
  `refs/heads/<branch>`, `refs/tags/<tag>`, or a bare branch/tag name. Short and
  uppercase SHAs are rejected, and a bare name that exists as both a branch and
  a tag fails as ambiguous.
- Unknown keys are errors, like any other field in a workflow.

The definition is resolved when the job is queued, and in `vole workflow check`
when the checkout's remote or configured forge can resolve it. A mutable ref is
resolved to its exact commit once; the queued run pins that commit, and moving
the branch or tag afterwards cannot change it. Tracking a mutable ref trusts the
source repository's maintainers to change what runs in your repository on future
runs; prefer a full commit SHA for release- or security-sensitive workflows.
Resolution fails clearly for a missing repository, private or otherwise
inaccessible repository, missing ref or commit, missing file, invalid PacaFile,
or a definition whose platform/architecture does not match the job's `guest`.

**Shared image sources must be public in this version.** Cross-repository
references are always resolved anonymously and only from public repositories: the
triggering account is never used to read a private source repository. This holds
for every queue path—regular pushes, manual dispatch, event-triggered runs
(`issue`, `comment`, `change-request`, `schedule`, and `workflow-run`),
combined results, **Allow CI**, and reconciliation. Private shared images are not
supported yet. A missing repository, a private repository, and any other
inaccessible source return the same error, so image resolution cannot be used to
probe private repository names. Error messages never include the definition's
contents.

A resolution failure skips only the affected job and is logged with the actual
problem; other jobs and workflows in the same commit, including local-image
workflows, still queue. Jobs that depend on a skipped job through `needs:` are
skipped transitively too, so no queued job waits on a dependency that has no run.
Reconciliation applies the same public-only resolution as a push and advances the
ref cursor after skipping an unresolvable job. The protected-branch landing gate
and merge-when-ready also report a skipped required image job as a non-wait gap
naming the image error, rather than waiting for a run that will never exist.

A mutable `ref` resolves once to its exact commit at queue time. The resolved
text and its SHA-256 digest are pinned into the queued job exactly like a local
image definition. The runner executes those pinned bytes and never re-resolves
`ref` or fetches a branch or tag. Run pages and setup logs show the provenance as
`repo:path@commit`, or `repo:path@ref (resolved <commit>)` for a mutable ref,
alongside the resolved digest. Local
`image-file: <name>` references keep their existing resolution, digest, cache,
record, and provenance behavior unchanged.

A definition is validated and pinned when the run is queued. A Pacafile
declares its own platform and architecture (or inherits them from a catalog
bootstrap), and they must match the job's `guest`, so a definition cannot build
on a runner of the wrong guest. Every definition carries a `bootstrap` source
and builds from installation media without any image store. Source media is
pinned by SHA-256 and cached by Paca under `<PACA_HOME>/cache/bootstrap/`.
See [Image reference](#image-reference) for Vole's policy.

#### `guest`

The guest a job runs in, as one `<os>-<arch>` slug:

```yaml
jobs:
  build:
    guest: linux-arm64
    image-file: go
    steps:
      - run: go build ./...
```

The supported values are `linux-amd64`, `linux-arm64`, `macos-arm64`, and
`windows-amd64`. Windows guests run on Windows Hyper-V/HCS hosts only; they are
not offered by Linux or macOS hosts, and Windows arm64 is not supported. A
runner advertises the guests it can actually boot, and the scheduler only leases
the job to one that offers this guest. An image whose manifest records a
different guest is refused before the VM starts.

The workflow spelling is `macos`; Paca writes the same guest as `darwin` in an
image manifest. Vole maps the two, so `guest: macos-arm64` matches a macOS image.

The older `platform:` and `architecture:` pair is still accepted while existing
workflow files migrate, but new workflows should write `guest: <platform>-<arch>`.
A job cannot use both spellings.

A runner started without `--guest` derives its pairs from what its executor can
boot: a Linux host offers `linux/<host arch>`, a macOS arm64 host offers
`macos/arm64` and `linux/arm64`, and a Windows amd64 host offers `windows/amd64`
plus `linux/amd64` when Paca's Linux HCS assets are installed. A Linux pair is
only offered when Paca's guest assets are installed. See
[Runners](runner.md#platform-and-architecture).

#### `runs-on`

A single machine label or a list of them:

```yaml
runs-on: gpu
runs-on: [gpu, fast]
```

A runner must carry every listed label to receive the job. An absent or empty
`runs-on` means any runner of the requested guest may take the job. Duplicate
labels are ignored; at most 8 labels may be declared. Each label must match:

```text
^[a-z0-9][a-z0-9._-]{0,31}$
```

That is 1–32 characters: lowercase letters, digits, `.`, `_` and `-`, starting
with a letter or digit.

`runs-on` is for a machine or a pool, not a guest. A guest-shaped label
(`linux`, `macos`, `darwin`, `windows`, `amd64`, `arm64`, `aarch64`, and their
spellings) is refused at push with a message naming `guest:` instead. Move the
old labels to `guest: <os>-<arch>`; keep `runs-on` only for real machine labels.

See [Runners § Start a runner](runner.md#start-a-runner) for how a machine
advertises labels.

#### `network`

Whether the job's VM can reach anything outside it:

```yaml
jobs:
  fetch:
    guest: linux-amd64
    image-file: go
    network: bridge
    steps:
      - run: go mod download
```

`bridge` gives the VM a NAT device. `none` withholds it, and a step that tries to
reach out then fails to resolve a host, which is the answer a job that does not
need the network should get. Only these two values are accepted; there is no
`host`, because a job that shares the runner's network is not isolated from it.

On a Linux guest Paca calls its NAT device `nat`; on a macOS guest it is
`bridge`. The workflow field does not change: it says whether a job may reach
out, not how the runner provides the route.

The job decides, and the machine's own setting fills in only when the field is
absent:

| Job says | Runner can give bridge | Runner cannot |
|---|---|---|
| nothing | bridge, as the runner was started | none, as the runner was started |
| `none` | none | none |
| `bridge` | bridge | the job waits for a runner that can |

A job that asks for `bridge` is only leased to a runner started with
`--network bridge`, so it waits for a capable machine instead of running without
the network it asked for. A job that asks for `none` gets none from either kind
of runner, so the same workflow is isolated the same way everywhere.

A `vole workflow run` applies the same rule: the job's request wins over the
command line, and a `bridge` job is refused when the local run was started with
`--network none`.

#### `env`

Environment variables for every step of the job, on top of the image's own. Later
values win, so a job can change something its image set:

```yaml
jobs:
  test:
    guest: linux-amd64
    image-file: go
    env:
      GOCACHE: /cache/go-build
      GOFLAGS: "-mod=readonly"
    steps:
      - run: go test ./...
```

| Constraint | Value |
|---|---|
| Maximum entries | 64 |
| Key syntax | `^[A-Za-z_][A-Za-z0-9_]*$` |
| Maximum value size | 8 KiB |
| Line endings | Values must be one line; `CR`/`LF` are rejected |

`CI`, `VOLE_CI`, `GIT_TERMINAL_PROMPT`, `HOME` and `TMPDIR` are set by the runner and
cannot be replaced: the sandbox depends on them, so the push that tries is refused
rather than silently disagreeing with it. `VOLE_RUN_ID`, `VOLE_REPO`,
`VOLE_SSH_COMMAND` and `VOLE_KNOWN_HOSTS` are reserved for the same reason: they point
a job at its credential, and a workflow that could rewrite them could redirect the
push. `VOLE_LIBRARY_ROOT` is reserved too: the runner sets it to the read-only
pinned library root for a `uses:` job, and a workflow cannot point it elsewhere.

This is how a job opts in to something the runner provides but does not decide for
it. The job cache is the one that matters today: the runner mounts a directory at
`/cache` and sets no variable for it, so pointing `GOCACHE` (or `CARGO_HOME`, or
`npm_config_cache`) there is what makes the cache shared. See
[Runners § Caching](runner.md#caching).

#### `secrets`

The repository secrets this job reads. Each entry is a name, never a value: the
instance supplies the values when the job is leased, and the name is also the
environment variable a step finds it in. One name may be written on its own:

```yaml
jobs:
  deploy:
    guest: linux-amd64
    image-file: go
    secrets: DEPLOY_KEY
    steps:
      - run: ./deploy.sh
```

or as a list:

```yaml
    secrets: [DEPLOY_KEY, REGISTRY_TOKEN]
```

Names are upper-case letters, digits and `_`, at most 64 bytes, starting with a
letter. A name that repeats another entry is refused, and so is one the runner sets
itself (`CI`, `VOLE_CI`, `HOME`, `TMPDIR`, `GIT_TERMINAL_PROMPT`, `VOLE_LIBRARY_ROOT`,
and the `VOLE_EVENT*` variables). A `uses:` caller job instead writes an explicit
`ALIAS: SOURCE_SECRET_NAME` mapping; see [Shared job definitions](#shared-job-definitions).

A declared name the repository has no value for is not an error at push time and
does not fail the job. The variable is left **unset** — a step can tell that apart
from empty — and the runner writes one line to the log:

```
vole: DEPLOY_TOKEN is not set for this repository, so this job runs without it.
```

A step that requires one says so with the shell's own check:
`: "${DEPLOY_TOKEN:?DEPLOY_TOKEN is not set}"` on POSIX guests, or
`if (-not $env:DEPLOY_TOKEN) { throw 'DEPLOY_TOKEN is not set' }` on Windows.

A value is at most 128 KiB, the kernel's limit for one `NAME=value` string in a
process environment, and it is not part of the workflow, of any container argument,
or of any run record. A record names the version of each value the job ran with.

The runner renders the values delivered for an attempt into a mode-`0600` file in
a private mode-`0700` host directory outside the guest run directory, and passes
that source to Paca, which mounts it at `/tmp/vole-secrets.env` on POSIX guests or
`C:\run\vole-secrets.env` on Windows guests. Paca stages its own read-only copy
and excludes it from image commits and cache snapshots; Vole deletes its host copy
as soon as the VM is created (and on every failure or cancellation path). POSIX
values are `export NAME='value'` lines and Windows values are PowerShell
`$env:NAME = 'value'` lines. Every step sources the file before its own script, so
a value is in the step's shell and never its argv. Local `vole workflow run` uses
the same mount path, id, and cleanup.

On Linux guests Vole's root setup step localizes `/tmp/vole-secrets.env` to
guest-local storage owned by `root:root` with mode `0600`, detaches Paca's
read-only secret share, and removes `/paca/secrets` before any workflow step.
Unprivileged uids in the guest therefore cannot read the file, while root steps
can. On macOS and Windows guests every process in the job VM can read the
delivered file. Vole's masking is best effort as described below. There is no
expressions layer: a value is a variable, and a step that builds a name at
runtime reads the file itself.

The runner replaces each delivered value with `***` as the log is written, so a step
that prints one by accident does not put it in the log the instance stores. This is
best effort, and worth knowing exactly:

- a value that has been re-encoded — base64, hex, a URL escape, one field of a
  connection string — no longer matches, and is not masked;
- a value shorter than 4 bytes is not masked at all, because replacing every
  occurrence of `1` or `yes` would rewrite the log and protect nothing;
- an artifact, a site file or a release attachment is stored as the step wrote it,
  so a secret a step writes to a file it publishes is published.

#### `acts-as`

The bot account the job acts as:

```yaml
jobs:
  triage:
    guest: linux-amd64
    image-file: agent
    acts-as: coding-agent
    steps:
      - run: vole issue comment "$ISSUE" --reply-to "$COMMENT" -F reply.md
```

On a `uses:` job, a shared definition may name a default `acts-as`, and the
caller may supply its own because the account is deployment-specific. If both
name one, the caller's `acts-as` wins, and the definition may omit `acts-as`
when the caller supplies it.

The account must be a bot account (see
[Accounts and access § Bot accounts](accounts-and-access.md#bot-accounts)), and
the instance issues the run a credential for it when the job is leased: a key
generated for that run, written into the job, and gone when the run ends. The job
inherits the account's role, so nothing here grants more than that account may do.

Two things change, and only two:

- writing to the issues branch no longer requires `maintainer`. What a job may write
  there is what its account may do, asked the same way the browser asks: an account
  that may discuss files an issue and comments, an author manages the item it wrote,
  a maintainer triages any of them, and an account that may approve may approve. The
  credential adds no rule of its own; it removes the one requirement that made every
  metadata write a maintainer's act;
- the job can push to the instance without a long-lived key in a repository secret.
  The key is valid for this run, and a job whose account is retired or whose key has
  expired writes nothing. It can push and fetch Git refs and LFS objects for the
  job's repository, and for an `on.workflow-run` consumer it can read the log of the
  one run that triggered it; it cannot reach another repository or use the server's
  other SSH verbs.

The credential is a file, not a variable, and the runner points git at it, so a step
does not need to know it exists:

| Variable | Value |
|---|---|
| `VOLE_RUN_ID` | The run this job is executing. |
| `VOLE_REPO` | The repository, as the instance names it. |
| `VOLE_SSH_COMMAND` | The ssh command that uses the run's key and known_hosts file. |
| `VOLE_KNOWN_HOSTS` | The known_hosts file with this instance's host key. |

These four are set by the runner and cannot be replaced by the workflow's `env:`,
the same rule as `CI` and `HOME`. A job that names no `acts-as` gets none of them and no
credential, which is what every workflow had before this field existed.

#### `timeout`

A wall-clock budget for the job's steps, instead of a cap on each step separately:

```yaml
jobs:
  test:
    guest: linux-amd64
    image-file: go
    timeout: 2h
    steps:
      - run: go test ./...
      - run: go vet ./...
```

The budget starts with the first step and is spent in order. A step that declares its
own `timeout:` is still cut short when the budget ends first, and a step that declares
none runs with whatever is left, so one long step is enough to say:

```yaml
jobs:
  agent:
    guest: linux-amd64
    image-file: agent
    timeout: 4h
    steps:
      - run: run-the-session
```

When the budget is spent before a step starts, that step does not run and the job
fails, with one line in the log saying so. The field is optional: without it each step
is bounded by its own timeout, which is how a workflow worked before the field
existed.

The image build is not part of the budget. It has its own cap, so a slow build cannot
eat the time the steps were given.

`timeout` is at most 4 hours, and a step whose own timeout is longer than the job's is
refused at push time: the budget would end first, so the step could never use it.

#### `retry`

Bounded automatic retries for a job that talks to the outside world or runs on a
flaky runner:

```yaml
jobs:
  notify:
    guest: linux-amd64
    image-file: tools
    network: bridge
    retry:
      max-attempts: 4
      backoff: 30s
    steps:
      - run: ./notify.sh
```

`max-attempts` is the total number of attempts, including the first, from 1 to 10.
`backoff` is the delay after the first failed attempt; it is optional and defaults
to `30s`. Each further failure doubles the delay, capped at one hour. `backoff`
must be between 1 second and 1 hour.

A failed attempt with retry budget remaining goes back to the queue as a fresh
attempt after the delay. It does not hold a runner while waiting, and the schedule
is persisted in the instance database so a restart does not lose it. Each attempt
keeps its own log and record. A run becomes `failed` or `error` only after the last
attempt, and `on.workflow-run` triggers fire once for the final result, not for
intermediate failed attempts. Canceled and superseded runs are never retried.

The `max-attempts` cap also bounds lost-runner recovery for that job, sharing the
same total attempt budget. Jobs without a `retry` block are not retried after a
failed step; lost-runner recovery keeps its existing five-attempt cap.

Retrying a job retries the whole job from its first step. Steps with external side
effects — deployments, messages, uploads — should therefore be idempotent, for
example by sending the run id as an idempotency key. Use a separate notification
or integration job with retries rather than making every build job retryable.

#### `steps`

A non-empty list of shell steps, at most 100. Steps run in order. A step that exits
non-zero stops the job and becomes the job's exit code.

Steps run inside the job's VM, in the disposable checkout. They share the guest
and its writable overlay with the other steps in the same job. POSIX guests run
each step with `/bin/sh -c`; Windows guests run each step with
`powershell.exe -NoProfile -NonInteractive -Command`, so write Windows step
scripts in PowerShell.

Guest paths are `/workspace`, `/cache`, and `/run/vole` on POSIX guests, and
`C:\workspace`, `C:\cache`, and `C:\run\vole` on Windows guests.

##### Step fields

| Field | Type | Required | Default | Meaning |
|---|---|---|---|---|
| `name` | string | no | first line of `run` | Display name in the log. |
| `run` | string | yes | — | Shell command executed with `/bin/sh -c` on POSIX guests or PowerShell on Windows guests. |
| `timeout` | duration string | no | the job's remaining budget, or `10m` | Maximum time for this step. |

```yaml
steps:
  - name: test
    run: go test ./...
    timeout: 20m
```

`run` is trimmed and must not be empty. The maximum size is 64 KiB. `name` is
trimmed; when omitted it is derived from the first line of `run`, shortened to 60
characters.

`timeout` uses Go duration syntax (`90s`, `10m`, `1h`). It must be positive and no
more than 4 hours, and it may not be longer than the job's own `timeout` when that is
declared. When a step times out, the job fails and its VM is stopped.

A step that declares no timeout of its own runs with the rest of the job's budget,
or 10 minutes when the job has no budget. See the job's [`timeout`](#timeout), which is the budget the step runs inside.

#### `artifacts`

A list of file patterns to publish when the steps succeed. At most 32 declarations
are allowed.

| Field | Type | Required | Default | Meaning |
|---|---|---|---|---|
| `name` | string | no | none | Makes this declaration a named, addressable artifact set; unique in the workflow. |
| `path` | glob string | yes | — | Files to publish, relative to the checkout. |
| `release` | boolean | no | `false` | Also attach the matches to the tag's release. |

```yaml
artifacts:
  - path: dist/*
  - path: dist/checksums.txt
    release: true
```

`path` rules:

- Must be relative to the checkout; absolute paths and `..` segments are rejected.
- Maximum 256 bytes.
- May name a file, a directory, or a glob. A trailing `/` is rejected; write
  `dist`, not `dist/`. `.` is the checkout root and is refused.
- A directory declaration publishes every regular file under it, relative to
  that directory: `dist/apt` publishes `Packages`, while `dist` publishes
  `apt/Packages`, `yum/repodata/repomd.xml`, and the flat files beside them.
- A glob uses one-segment glob semantics. `dist/*` matches files directly in
  `dist/` but not files in `dist/sub/`.
- `**` is rejected; use a directory declaration or more patterns.
- A pattern that matches nothing fails the job.
- A match from a glob is published under the path it has relative to the
  declaration's static root, which is the segments before the first glob.
  `dist/*` publishes base names, the behavior existing workflows use; `dist/*/*`
  keeps one directory level (`apt/Packages`); `dist/apt/*` publishes base names;
  a literal path publishes its base name. A directory declaration uses the
  directory itself as the root. The same paths are used for run downloads and
  release attachments.
- Two matches that resolve to the same published path are refused because they
  would publish under one name.
- A published path is slash-separated, at most 1024 bytes, and may not contain an
  empty segment, `.`, `..`, a backslash, or a control character.
- `.git` is never published; symlinks and non-regular files are skipped.

`release: true` requires the workflow to declare `on.push.tags`. The job must run
for an annotated tag; a branch run or a lightweight tag cannot publish a release.
Release artifacts are attached to the tag's release in addition to being run
artifacts. The runner must hold the `runner` role to upload artifacts and attach
them to a release; maintainers and admins count implicitly. See
[Releases](releases.md).

#### `needs`

A job ID or list of job IDs in the same workflow that must succeed before this
job may be leased. A failed, canceled, or error dependency cancels queued
dependents (and cascades); an unknown job, self-dependency, or cycle fails
validation when the workflow is pushed. A job with `needs` is queued with its
workflow occurrence and becomes leasable as soon as every dependency passes.

#### `inputs`

A list of named artifact sets to materialize before the first step:

| Field | Type | Required | Default | Meaning |
|---|---|---|---|---|
| `artifact` | string | yes | — | Name of a named artifact declaration. |
| `from` | string | yes | — | Producer job ID in this workflow, or `run` for the triggering `on.workflow-run` run. |
| `path` | string | yes | — | Destination relative to the checkout. |

`from: <job>` requires that job to also appear in `needs` and to declare a named
artifact with that name. `from: run` requires an `on.workflow-run` trigger and
resolves the named artifact from the successful triggering run. The server pins
the exact producer run, attempt, manifest digest, and file list; a requeue of the
consumer reuses the pin. A destination is a new file or directory path and cannot
collide with the checkout, a symlink, or another input.

#### Job `concurrency` and `interruptible`

`concurrency` takes the same `group`, `policy`, and `cancel-in-progress` fields as
the workflow-level block and replaces the workflow block and implicit default for
this job. `policy: queue` keeps every queued occurrence in the job's group.
`interruptible: false` keeps a running job from being stopped by another run's
`latest` policy; the successor waits for it to finish. Queued jobs can still be
superseded before they start.

#### `coverage`

Declares one coverage report for the job:

```yaml
coverage:
  path: coverage.out
  format: go-coverprofile
```

| Field | Type | Required | Default | Meaning |
|---|---|---|---|---|
| `path` | string | yes | — | Literal report file relative to the checkout. |
| `format` | string | yes | — | `go-coverprofile`, `lcov`, or `cobertura`. |

`path` is one regular file, not a glob or directory. It must be relative to the
checkout, at most 256 bytes, and cannot contain `..`. A report larger than 32 MiB
is refused. The runner revalidates both fields before acting on a lease. On a
successful job the declared file must exist or the job fails; on a failed job no
coverage is uploaded.

The runner uploads the raw report; the server parses it. A parse failure is kept
with the run result rather than failing the job, and the report itself is still
downloadable. Source paths are normalized to checkout-relative paths; Go
coverprofiles map through the committed `go.mod` module path.

The run page shows the parsed total and per-file breakdown. The change-request
Files tab marks added lines covered or uncovered and reports changed-line
coverage; multiple reports on the same commit are unioned by line, not averaged.
There is no threshold field in the workflow: a limit that must block landing is an
ordinary step failure, so the required check remains the job's own result.

#### `pages`

Publishes one directory as the repository's website.

| Field | Type | Required | Default | Meaning |
|---|---|---|---|---|
| `path` | directory string | yes | — | Directory to publish, relative to the checkout. |

```yaml
pages:
  path: site/
```

`path` must be relative, at most 256 bytes, and must not climb out of the
checkout with a `..` path segment or contain glob characters (`*`, `?`, `[`). A trailing `/` is accepted and trimmed. The directory
is published after the steps pass, using the same rules as
`vole pages deploy`.

Only one job in a workflow may declare `pages`. The target branch is set by the
instance (`pages_ref`), not by the workflow. The deploy is refused if the run is no
longer the newest commit on its branch. The runner must hold the `runner` role,
which is what authorizes the push to the site branch; maintainers and admins are
runners implicitly. See [Workflows § Publish a website](#publish-a-website).

### Context and expressions

A workflow file is not a template. There is no `${{ }}` and no substitution in a
step's `run`: `env` values are literal, a step executes the shell it is given, and
everything the run knows arrives as an environment variable, a declared secret, or
the event file. A manual input is read from the event file like any other event
data:

```yaml
on:
  workflow-dispatch:
    inputs:
      environment:
        type: choice
        options: [staging, production]
jobs:
  deploy:
    guest: linux-amd64
    image-file: go
    steps:
      - run: |
          environment="$(jq -r '.inputs.environment' "$VOLE_EVENT_PATH")"
          [ "$environment" = production ] || exit 0
          ./deploy.sh
```

`jq` is an example, not a dependency: the image is the dependency manifest, so
install the JSON reader the step uses. A job from a shared job definition reads its
resolved `with` inputs and defaults from `.inputs` in the same event file.

This is a decision, not an unfinished feature:

- The shell is already the expression language. A second one would mean two ways
  to write the same comparison, with its own parser, type rules, functions, and
  escaping, all validated on every push.
- Event data is untrusted. A comment body, an issue title, or a manual input is
  text someone else wrote; substituting it into `run` would turn data into code.
  A file keeps it data, and the shell's quoting rules apply.
- A secret is a value, not a name to build. It already arrives as an environment
  variable; an expression would invite it into a command line or a log line.
- The parts of a workflow that usually need expressions — `if`, matrix values,
  job outputs — are not in the format. Dependencies and artifact inputs (`needs`,
  `inputs`) are typed fields with their own small, checkable rules rather than a
  general language.

### What a workflow cannot express

The format deliberately supports push and event triggers with jobs of shell steps.
It does not support:

- general job outputs or a fan-out/fan-in graph beyond named `needs` dependencies
- a build matrix or per-step conditions (`strategy`, `if`, `continue-on-error`)
- step-scoped secrets, expressions for building a secret name, or a value written
  in the workflow file; secrets are job-scoped and the instance holds the values
- expressions or `${{ }}` contexts; the shell is the expression language and the
  event file is the context. See [Context and expressions](#context-and-expressions).
- cache keys, or arbitrary artifact downloads; handoff is only through declared
  named `inputs` (`from` a job or the triggering run)
- expression-built concurrency keys or cross-repository groups; concurrency uses
  typed selectors or a literal name within one repository
- sidecar services: `services:` was removed, so a workflow that still declares it
  fails validation. Start the server in a step and wait for it, or build it into
  the job's image
- workflow-level `env`, working directories, or shells; `env` is per job and every
  step runs through `/bin/sh -c` in the checkout
- shared job definitions beyond a single-job template pinned to one public
  repository: no multi-job definitions, outputs, nested `uses:`, auto-updating
  lockfiles, private library sources, shared secret scopes, or shared policy
  references in v1. Shell in an image remains another reuse path
- environments, deployment approvals, per-job permissions, or OIDC
- event payloads larger than 64 KiB; a long body is clipped in the pinned event

Combined results for a commit under review are still produced automatically by the
server; `on.change-request` is the event trigger, not the combined-result scheduler.
A local `vole workflow run` skips triggers and `runs-on`, publishes no artifacts,
does not resolve artifact inputs, deploys no site, and has no event payload for
ordinary jobs. A `uses:` job writes the resolved-input event payload described
in [Shared job definitions](#shared-job-definitions). It applies a job's `network:`
and egress `policy:` declaration, so a `bridge` or policy job needs
`--network bridge` here too, and accepts `--policy <preset|file>` operator layers
just like a runner. It refuses a job whose `guest` this machine does not offer,
unless `--guest <os>-<arch>` names one deliberately. It reads the secrets its jobs
declare from the instance the checkout's remote names, and leaves the variables
unset — with a note — where it cannot. A `uses:` job is resolved through the
checkout's remote or `--remote` before running and materializes the same read-only
library root; when no remote can provide the library it fails clearly instead of
ignoring `uses:`.

### Validation and pinning

- The whole file is validated before a push is accepted.
- Unknown keys are errors; use the field names on this page.
- `version` must be `1`.
- The commit, workflow blob, image definition, egress policy declaration/file,
  display names, descriptions, steps, environment, `needs`, inputs, artifact
  declarations, concurrency group/policy, retry policy, and `interruptible` flag
  are pinned when a run is queued. Later edits do not change that run.
- A `uses:` job additionally pins the library repository, definition path, exact
  commit, definition blob and digest, resolved inputs, explicit secret
  alias/source mapping, and the materialized read-only `.vole/` file tree and
  digest. The server resolves it before queueing; the runner never re-resolves a
  ref.
- `vole workflow check` and `vole workflow run` use the same validation as a push.
  A local run executes in the job's image and skips `on.push` and `runs-on`; it does
  apply the job's `network:` and egress `policy:`, and refuses a `bridge` or policy
  job when the run was started with `--network none`. It also refuses a job whose
  guest this machine does not offer unless `--guest <os>-<arch>` overrides the check.

### Complete example

```yaml
version: 1
name: Verify and release
description: Test every matching push, then build a release from a version tag.
on:
  push:
    branches: [main, "release/*"]
    tags: ["v*"]
jobs:
  test:
    name: Unit tests
    description: Runs the test suite against the pinned toolchain.
    guest: linux-amd64
    image-file: go
    env:
      GOCACHE: /cache/go-build
      GOMODCACHE: /cache/go-mod
    steps:
      - name: unit tests
        run: go test -coverprofile=coverage.out ./...
        timeout: 20m
    coverage:
      path: coverage.out
      format: go-coverprofile
  release:
    name: Build release
    guest: linux-amd64
    image-file: release-toolchain
    steps:
      - name: build
        run: make dist
    artifacts:
      - path: dist/*
        release: true
```

## Image reference

A `.vole/images/*.yaml` file is a **Pacafile**: Paca's authoring format for one
image. Vole parses it with Paca's own `pacafile` package, so the schema, the field
names, and the error text come from Paca (`docs/pacafile.md` in the Paca
repository). This section covers where the file lives, the policy Vole adds, and
what the runner does with it.

```yaml
# .vole/images/go.yaml
version: v1alpha3
name: go
bootstrap: debian-bookworm-amd64
build:
  network: nat
  shell: /bin/sh -c
  env:
    DEBIAN_FRONTEND: noninteractive
  steps:
    - run: apt-get update && apt-get install -y --no-install-recommends jq
    - run: go install example.com/tool@v1.2.3
image:
  env:
    CGO_ENABLED: "0"
```

The schema is Paca's flat v1alpha3 format. `version` is optional and defaults to
`v1alpha3`.

Every image builds its own base from installation media. `bootstrap` accepts a
catalog source name, which also supplies `platform`, or a flat mapping with
`catalog` or `url` and `sha256`; custom media also sets `platform`:

```yaml
# .vole/images/ubuntu.yaml
version: v1alpha3
name: ubuntu
bootstrap: ubuntu-24.04.5-amd64
build:
  network: nat
  steps:
    - run: apt-get update && apt-get install -y --no-install-recommends jq
```

Pacafiles are always complete image definitions; `from` was removed in
v1alpha3. Catalog names such as `macos-27.3.1-arm64` and
`windows-11-enterprise-eval-amd64` select the official Apple restore image and
Windows installation ISO without spelling out vendor URLs in the definition.
Run `paca image bootstrap --list` on a runner to see the catalog, or use an
explicit `url`/`sha256` mapping for a private mirror. The runner hands the
pinned definition to `paca build`; Paca downloads and verifies the media, installs
the OS, provisions the agent, and runs the build steps. The first build can take
much longer than a build with package-only steps, especially for macOS and
Windows, and the runner must be able to reach the source URL. Build steps are
optional, so a base image can be defined by `name` and `bootstrap` alone.

### Location, naming, and limits

| Item | Value |
|---|---|
| Location | Directly under `.vole/images/`; subdirectories are rejected |
| Extension | `.yaml` or `.yml`, as for a workflow |
| Reference | `image-file: <name>` (extension optional), or `{repo, path, ref}` for a pinned cross-repository definition |
| Name | `name` must equal the file's base name |
| Maximum file size | 64 KiB |
| Maximum build steps | 100 |
| Maximum step command | 64 KiB |
| Maximum `env` entries | 64 per mapping |
| Maximum `env` value | 8 KiB |

A definition is named by its filename without the extension, and
`name` must match, so the file and the reference agree:

```text
.vole/images/go.yaml      -> image-file: go
.vole/images/go.yml       -> image-file: go
.vole/images/release.yaml -> image-file: release
```

Two files for one name (`go.yaml` and `go.yml`) are rejected as ambiguous.

### What Vole requires

Paca defines the fields. Vole refuses a Pacafile it could not build the way it
says, at push time rather than halfway through a job:

- **A guest that matches the job.** `platform.os` and `platform.arch` must equal
  the job's `guest` platform and architecture.
- **A self-contained recipe.** The recipe must carry a `bootstrap` source whose
  media has a SHA-256 checksum matching the definition's platform. Vole keeps no
  image store and refuses a remote or local prebuilt base: every input is in the
  PacaFile, so each capable runner can build the image. The runner names the
  local image from a digest of its build-affecting fields and never publishes it.
- **A shell.** `build.shell` (or a step's `shell`) names the command prefix for a
  `run` step. Vole defaults to `/bin/sh -c` on POSIX guests and `cmd /c` on
  Windows guests.
- **Run steps only.** `copy` and `reboot` are refused: the image is built before
  the job tree is mounted, and a job image is not rebooted while it is built.

### Fields the runner honours

| Field | Meaning |
|---|---|
| `platform.os`, `platform.arch` | The guest, checked against the job |
| `resources.disk` | Writable disk capacity; for Linux it sizes the scratch/overlay disk |
| `build.shell`, `build.user`, `build.workdir` | Defaults for the build steps; `build.user` is not supported on Windows |
| `build.env` | Environment for the build steps only |
| `build.steps[].run` | A command, run in order, as root by default on POSIX guests |
| `build.steps[].env`, `workdir`, `user`, `shell` | Per-step overrides; `user` is not supported on Windows |
| `image.env` | Environment recorded in the image and used by the job |

Every other field is refused rather than silently ignored: `resources.cpu` and
`resources.memory` (the runner sets the VM's CPU and memory limits), `context`
(there is no build context), `build.timeout` (the job's timeout bounds the run),
`build.vtpm`, `build.cache`, `build.secrets`, `build.caches`,
`build.network: none`, the step-level equivalents, and `image.entrypoint`, `cmd`,
`workdir` and `user` (the runner supplies the command and its user).

### Environment

`build.env` shapes the build; `image.env` becomes part of the image and applies
when the job runs. They are separate because they do different things: a variable
a build step needs is not automatically set at runtime, and the other way round. A
job's own `env:` applies last and wins, so a workflow can point a shared image at
a different cache directory without editing the definition.

The runner mounts `/cache` and sets no variables for it; `image.env` is where a
definition opts in. Point the toolchain's own variables at it and downloads are
reused between jobs:

```yaml
  image:
    env:
      GOMODCACHE: "/cache/go-mod"
      GOCACHE: "/cache/go-build"
```

`/tmp` is a memory-backed tmpfs and `HOME` points there for everything else; the
XDG convention (`XDG_CACHE_HOME: /cache/xdg`) covers tools that follow it. See
[Runners § Caching](runner.md#caching). Check that anything calling `getpwuid` has
a passwd entry for the uid the job runs as — see
[Runners § How a job runs](runner.md#how-a-job-runs).

### Execution and caching

The runner runs `paca build` on the pinned definition, which installs the
bootstrap media, runs the build steps, and writes the image under a structural
digest of the definition's build-affecting fields. A later job with the same
fields reuses that image even if comments, formatting, or the definition name
changed; a changed bootstrap, resource, step, step environment, or image
environment is a different digest and a new build. The exact definition text and its byte digest
are still pinned with each run. A package manager can chown files during the
build because the overlay belongs to the guest, not to the unprivileged runner.

The resulting job image must contain the job's step shell: `/bin/sh` on POSIX
guests or PowerShell on Windows guests. A Pacafile build step needs whatever
`build.shell` names; Windows defaults to `cmd /c`.

The image build uses Paca's NAT device when the runner can provide one, because a
package manager fetches packages. The job's `network:` does not constrain the
build. The builder has no host mounts and no build secrets from Vole. Workflow
job secrets are mounted only into the job VM at runtime; they are not build
inputs, and `secrets:` inside `.vole/images` remains refused.

An image definition is code: its build runs in a guest on the runner, so approving
a contributor tip that changes a definition also approves that build.

### Validation and pinning

- Paca's parser validates the whole document; unknown keys are errors.
- Vole's policy checks run at push time, for every local definition under
  `.vole/images/`, even if no job references it. Cross-repository reference
  syntax is checked at push time; resolution happens at queue time and in
  `vole workflow check`.
- The exact definition text and its digest are pinned with each run; the runner
  builds the pinned text, not what the checkout or source repository says later.
- A cross-repository reference is resolved anonymously from a public source
  repository in every queue path. A mutable branch or tag ref resolves once to
  its exact commit at queue time and the run pins that commit. The definition is
  validated with the same PacaFile and guest checks and recorded with
  `repo:path@commit` provenance, or `repo:path@ref (resolved <commit>)` for a
  mutable ref.
  Shared image sources must be public in this version; private shared images are
  a possible follow-up. A missing, private, or otherwise inaccessible source
  repository returns the same error. A failure skips only that job and names the
  actual problem in the server log; unrelated jobs still run. The runner never
  resolves the reference again.

### Image complete example

```yaml
# .vole/images/release-toolchain.yaml
name: release-toolchain
bootstrap: debian-bookworm-amd64
build:
  network: nat
  shell: /bin/sh -c
  steps:
    - run: apt-get update && apt-get install -y --no-install-recommends git make jq
    - run: go install example.com/release-tool@v1.4.0
image:
  env:
    CGO_ENABLED: "0"
    SOURCE_DATE_EPOCH: "0"
```

```yaml
# .vole/workflows/release.yaml
version: 1
on:
  push:
    tags: ["v*"]
jobs:
  release:
    guest: linux-amd64
    image-file: release-toolchain
    steps:
      - name: build
        run: make dist
    artifacts:
      - path: dist/*
        release: true
```

## Next

- [Set up a runner](deploy/linux.md#set-up-a-runner-on-linux) — provide a machine that can lease jobs.
- [Runners](runner.md) — registration, isolation, caching, logs, and scheduling.
