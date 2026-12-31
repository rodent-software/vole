# Software factory

A software factory turns work orders into reviewed, tested, released software
with as little manual handling as possible. Vole already has the pieces: issues
and labels are the queue, bot accounts are workers, workflows are stations,
per-run credentials are the workers' badges, change requests and protected
branches are the gates, and releases and sites are the outputs.

This guide configures an instance and a repository for an unattended agent loop,
with clear trust boundaries and a human release gate.

## How the pieces map

| Factory role | Vole feature |
|---|---|
| Work order | Issue, label, assignment, or comment |
| Dispatch | Workflow trigger on `issue`, `comment`, `change-request`, `workflow-run`, schedule, or manual dispatch |
| Worker identity | Bot account with `acts-as:` per-run credential |
| Workstation | Runner with `runs-on` labels, job image, timeout, cache, secrets |
| Work product | Branch push and change request, linked to the issue |
| Quality gate | Required CI checks, exact-commit approval, protected branch, required issue link |
| Output | Run artifacts, release files, channels, static site, `paca` images |
| Record | `vole` metadata branch, CI records in `data/instance.db`, and `data/audit.log` |

Jobs run on clean checkouts. A job can wait on named `needs` in the same
workflow and receive a producer's named artifact as a pinned input; across
workflows, `on.workflow-run` lets a successful producer hand an artifact with
`from: run`. There is still no matrix, `if`, or general expression language: the
shell is the expression language and the event JSON file is the context. Compose
stages with workflow dependencies or repository events.

## 1. Prepare the forge and runners

Deploy the forge first ([Deploy on Linux](../deploy/linux.md)). Then add at
least one runner host with Paca and its guest assets; [Runners](../runner.md)
covers registration, host keys, and sizing.

Create a dedicated runner bot and grant it the `runner` role on the repository:

```sh
vole admin --remote ssh://git@forge.example.com:2222 account create forge-runner-1 --bot --key forge-runner-1.pub
vole admin --remote ssh://git@forge.example.com:2222 acl set-role demo forge-runner-1 runner
```

Start the runner with labels for the work it should accept:

```sh
vole runner --remote ssh://git@forge.example.com:2222 \
  --label agent --network bridge --memory 8G --cpus 4 \
  --jobs 2 --known-hosts ~/.ssh/known_hosts --guest linux/amd64
```

`runner` may clone and fetch, lease jobs, report checks that count, and publish
declared sites and artifacts. It cannot push shared branches, triage, or approve.
Maintainers and admins count as runners implicitly; a runner bot cannot sign in
to the browser or become an instance admin. Add more runners for separate pools,
for example `--label gpu` for graphics or `--repos demo` to restrict which
repositories a machine serves.

Run one worker account per role. Do not reuse the runner's key as the worker's
credential; the run gets its own key through `acts-as:`.

## 2. Choose worker roles deliberately

Create the coding agent as a bot account:

```sh
vole admin --remote ssh://git@forge.example.com:2222 account create coding-agent --bot --key coding-agent.pub --role contributor
vole admin --remote ssh://git@forge.example.com:2222 acl set-role demo coding-agent contributor
# Or, for an unattended loop that pushes shared branches and runs CI immediately:
# vole admin --remote ssh://git@forge.example.com:2222 account create coding-agent --bot --key coding-agent.pub --role maintainer
# vole admin --remote ssh://git@forge.example.com:2222 acl set-role demo coding-agent maintainer
vole admin --remote ssh://git@forge.example.com:2222 acl show demo
```

A bot account is permanent and attributable. Its repository role is the whole
permission model:

- A `contributor` bot can discuss, file issues, and push only
  `refs/heads/contrib/coding-agent/`. Its change requests are allowed to run CI
  only after a maintainer chooses **Allow CI** for that exact commit. A new push
  needs another decision.
- A `maintainer` bot can push shared branches, triage issues, and receive declared
  repository secrets. Its pushes run CI immediately. It still cannot approve its
  own change requests, and it cannot become an instance admin or sign in to the
  browser.
- A `runner` bot leases jobs and reports results. Use it for the runner process,
  not for the worker's `acts-as:` identity.

A workflow job with `acts-as: coding-agent` receives a fresh key generated for
that run, delivered inside the VM and deleted when the run ends. The job inherits
the bot's role and can push and fetch Git refs and LFS objects for the job's
repository, ask `vole whoami`, and use the `vole issue` and `vole change`
commands that write through Git. A workflow-run consumer can also read the log
of the single run that triggered it with `vole run logs <run-id>`. It cannot
lease work, manage accounts, read secret values directly, reach another
repository, or run other server-querying verbs such as `vole run list`,
`vole change show`, `vole workflow dispatch`, or `vole secret`.

!!! warning "The agent's role is its blast radius"
    Issue and comment text is untrusted data. A worker that reads an issue and
    then pushes code can be steered by prompt injection into anything its role
    allows. A maintainer bot can push shared branches, approve other accounts'
    requests, and receive secrets its workflows declare; a contributor bot needs
    a person to allow CI and cannot move shared branches. Grant the role you
    intend to trust, review workflow, shared job definition and image changes,
    and keep repository secrets limited to what the job needs.

Create separate identities for separate jobs when their access differs, for
example `coder` and `reviewer`. A reviewer bot with the maintainer role can
approve another account's request; it still cannot approve a request it authored
itself. Keep a human as the final approval on releases and shared branches.

## 3. Build the worker image

The agent tool must be installed in the job's Paca image. A Pacafile is built
without a repository build context or build secrets, so fetch a pinned agent
release during the image build or start from an imported image that already
contains it:

```yaml
# .vole/images/agent.yaml
version: v1alpha3
name: agent
bootstrap: debian-bookworm-amd64
build:
  network: nat
  shell: /bin/sh -c
  env:
    DEBIAN_FRONTEND: noninteractive
  steps:
    - run: apt-get update && apt-get install -y --no-install-recommends ca-certificates curl git jq openssh-client && rm -rf /var/lib/apt/lists/*
    - run: |
        set -eu
        # Replace with your pinned agent release and checksum.
        curl -fsSL -o /usr/local/bin/agent https://example.invalid/agent
        chmod 0755 /usr/local/bin/agent
image:
  env:
    XDG_CACHE_HOME: /cache/agent
```

The image has network access during its build for package installation, but the
job's own `network:` still controls runtime access. Use `network: bridge` for a
job that calls a model API, installs packages, or pushes over SSH. Use
`network: none` for a job that only inspects the checkout; the runner fetches the
checkout before the VM starts, so a read-only check needs no network.

## 4. Define the dispatch workflow

Event filters keep a busy repository from waking an agent for every edit. The
following workflow starts on an issue assigned to `coding-agent` by a maintainer,
on a comment that mentions or replies to the agent from a maintainer, and on a
manual dispatch:

```yaml
# .vole/workflows/agent.yaml
version: 1
name: Coding agent
description: Run the coding agent for maintainer-assigned issues and replies.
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
  workflow-dispatch:
    inputs:
      issue:
        description: Issue id or #number to work on
        type: string
        required: true
jobs:
  agent:
    name: Work the order
    guest: linux-amd64
    image-file: agent
    runs-on: agent
    network: bridge
    timeout: 4h
    acts-as: coding-agent
    secrets: [MODEL_API_KEY]
    steps:
      - name: identify
        run: |
          set -eu
          vole whoami
          vole whoami --role
      - name: work
        run: |
          set -eu
          event="$VOLE_EVENT_PATH"
          issue_id=""
          change_id=""
          case "$VOLE_EVENT" in
            issue)
              issue_id="$(jq -r '.issue.id // empty' "$event")"
              ;;
            comment)
              if [ "$(jq -r '.comment_on' "$event")" = "issue" ]; then
                issue_id="$(jq -r '.issue.id // empty' "$event")"
              else
                change_id="$(jq -r '.change_request.id // empty' "$event")"
              fi
              ;;
            workflow_dispatch)
              issue_id="$(jq -r '.inputs.issue // empty' "$event")"
              ;;
          esac
          [ -n "$issue_id$change_id" ] || { echo "event named no work item" >&2; exit 1; }
          export ISSUE_ID="$issue_id" CHANGE_ID="$change_id"
          # Replace this with your agent. It can read the full record with the
          # vole CLI and write the result as a branch, request, and comment.
          /usr/local/bin/agent run
```

`workflow-dispatch` inputs are typed and reach the job through the event file,
not through shell interpolation. A manual run is available to maintainers and
instance admins from the workflow page or the CLI:

```sh
vole workflow dispatch --workflow .vole/workflows/agent.yaml \
  --ref main --input issue=<issue-id-or-number>
```

The event payload is pinned when the run is queued. A body over 16 KiB is clipped
and the entity carries `body_truncated: true`; a job that needs the complete
record should run `vole issue show "$ISSUE_ID"` (which fetches the `vole` branch
using the run credential) or `vole change list` rather than relying on the
clipped text.

### Share job definitions from a library repository

Keep shared agent job definitions and scripts in one public library repository
and use them from consumer repositories instead of copying files. A source can
pin an exact commit, a branch ref, a tag ref, or a bare branch/tag name:

```yaml
jobs:
  review:
    # Track main; each queued run pins the commit the ref resolved to.
    uses: factory/.vole/jobs/review.yaml@refs/heads/main
    with:
      model: deepseek/deepseek-flash
    secrets:
      DEEPSEEK_API_KEY: MODEL_API_KEY
```

The library's shared job definition lives under `.vole/jobs/`, declares
inputs/secrets at the root, and uses the pinned `.vole/` tree exposed as
`$VOLE_LIBRARY_ROOT`:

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
  acts-as: rodent-reviewer
  secrets: [DEEPSEEK_API_KEY]
  steps:
    - run: bash "$VOLE_LIBRARY_ROOT/.vole/agents/review.sh"
```

The run still belongs to the calling repository: its event, concurrency, roles,
runner labels, and secrets apply, and the server checks `acts-as` in the caller.
Only explicitly mapped caller secrets are delivered, under the job definition's
alias name; there is no implicit `inherit` or library secret access. Library
sources are public-only. A mutable ref is resolved once when the job is queued,
and the run pins that exact commit; moving the branch or tag afterwards cannot
change an already-queued or running job, and a later trigger resolves the new
tip. Full commit SHA pins are still recommended for release- or
security-sensitive workflows. `image-file: agent` inside the shared job
definition resolves from the library at that same pinned commit and the library
tree is mounted read-only. A missing or private library skips only that job and
its dependents. Multi-job shared definitions, outputs, nested `uses:`,
auto-updating lockfiles, private library sources, and shared secret scopes are
out of scope for v1.

To update an exact consumer pin, open a normal change request in the consumer
repository that changes the `uses:` commit SHA. Normal repository access,
reviews, checks, path rules, and landing apply; no special cross-repository
command or dependency declaration is involved.

### Triggers and filters

| Trigger | Actions | Useful filters |
|---|---|---|
| `on.issue` | `opened`, `edited`, `assigned`, `closed`, `reopened` | `assigned-to`, `mentioned`, `author.name`, `author.role` |
| `on.comment` | `created`, `edited`, `deleted` | `mentioned`, `replied-to`, `kinds`, `include-self`, `author.name`, `author.role` |
| `on.change-request` | `opened`, `updated`, `ready`, `conflicted`, `closed`, `merged` | `mentioned`, `author.name`, `author.role` |
| `on.workflow-run` | `succeeded`, `failed`, `canceled` | `workflows`, `jobs` |
| `on.schedule` | cron in UTC | at most 5 schedules |
| `on.workflow-dispatch` | manual run | typed inputs, at most 10 |

`mentioned`, `replied-to`, and `kinds` are alternatives for a comment; a comment
matches when it names an account, answers one, or has a listed kind such as
review comment. By default a comment is never treated
as addressed to its own author, so an agent's reply does not wake itself; set
`include-self: true` on `on.comment` when a single-account agent intentionally
wakes itself with an explicit handoff mention. `include-self` does not apply to
`replied-to`: a reply to the same account never matches, so thread replies on an
agent's own review replies cannot re-trigger it. Mentions inside
inline code or fenced code blocks are ignored. `author.role: maintainer` admits
maintainers and admins; use `author.name` for an explicit list. A comment can be
both a mention and a reply to different accounts in the same trigger.

An `issue` event fires at the default branch tip and includes the issue body,
labels, assignees, and mentions. A `change-request` event checks out the base
branch tip, not the proposed head: its payload carries `base_sha`, `head_sha`,
and `changed_files`; a `conflicted` event also carries `conflicts`, the paths
that do not merge cleanly. A review agent that needs the proposed code must fetch
the head by id with its run credential:

```sh
head_sha="$(jq -r '.head_sha // empty' "$VOLE_EVENT_PATH")"
git fetch origin "$head_sha"
git switch --detach "$head_sha"
```

## 5. Run the loop

### Intake

A maintainer files or triages an issue, adds labels such as `agent` or
`needs-agent`, and assigns `coding-agent`. Assignment alone is not an
authorization boundary, which is why the workflow above also filters
`author.role: maintainer`. A contributor can assign an issue to an agent, but
that issue does not satisfy the maintainer filter and does not start the job.

A bot may be assigned like any account, and `vole issue list --assignee
coding-agent` shows its workload. Use labels for queue state, for example
`agent-queued`, `agent-working`, `needs-review`, and `blocked`. Update them with
`vole issue edit` or the browser; label changes are ordinary edits, so a workflow
that needs to react to them can listen for `issue.edited` and read the labels
from the event file.

### Work

The job starts at the default branch tip in a clean checkout. The agent reads
the event file, fetches the complete issue, and does its work. The run credential
already points Git and the CLI at the forge:

```sh
git config user.name coding-agent
git config user.email coding-agent@bots.invalid
branch="agent/issue-$ISSUE_ID"
# A contributor bot must use its namespace instead:
# branch="contrib/coding-agent/issue-$ISSUE_ID"
git switch -c "$branch"
# Edit files, run tests, and commit.
git add -A
git commit -m "Work on issue $ISSUE_ID"
git push -u origin "HEAD:refs/heads/$branch"
vole change new \
  --title "Work on issue $ISSUE_ID" \
  --base main --head "$branch" \
  --closes "$ISSUE_ID" \
  -F change-description.md
vole issue comment "$ISSUE_ID" -F report.md
```

A contributor bot must push to `refs/heads/contrib/coding-agent/<branch>` and
name that head in `vole change new`; its change request waits for **Allow CI**.
A maintainer bot can use a shared branch name such as `agent/<issue>`, and its
push starts CI immediately. Writing the branch and change request with the run
credential is the same metadata path the browser uses; the bot cannot use the
credential to change another account's issue or approve its own request.

The run may finish before the CI result it triggered. The change request records
both the work and the run the branch started; reviewers and the next event see
the full state. By default, a newer event for the same issue or comment retires
older queued runs of the same workflow and trigger, and a newer push cancels
queued runs for the replaced commit and asks a running job to stop at its next
heartbeat. Explicit `concurrency` blocks override those defaults. Use
`policy: queue` on a workflow that must keep every queued event occurrence, such
as one run per submitted review.

For single-flight work across trigger types, declare an explicit concurrency
group. A workflow that listens only to `issue`, `comment`, and `change-request`
events can keep one run per issue or change request with:

```yaml
concurrency:
  group: [workflow, entity]
  policy: latest
  cancel-in-progress: false
```

Agent runs write branches, comments, and reviews, so do not ask Vole to cancel
one in progress when another event arrives. With `cancel-in-progress: false` the
active run finishes normally and at most the newest waiting run remains queued;
an explicit handoff mention can then start the next pass after the current work
is complete.

The dispatch example above also accepts `workflow-dispatch`, where no issue or
change-request entity exists. A selector must be available for every trigger of
the workflow, so either split manual dispatch into its own workflow or use a
selector the manual run also has, such as `[workflow]` or a `literal:` key. That
choice serializes manual runs together with event runs; for per-issue keys keep
the event workflow separate from the manual entry point.

`latest` retires older queued runs, and `cancel-in-progress` asks an interruptible
running job to stop; the newer run waits until the old lease is released, so two
agent runs cannot overlap in the group. Leave `cancel-in-progress` off for agent
workflows: an agent push or comment in progress can be canceled before it
finishes its writes, and later events can otherwise supersede the review run
that was meant to resolve its review threads. Use `policy: queue` instead when every
queued occurrence must execute in order, including each submitted review, and
`interruptible: false` on release or deployment jobs that must finish once started.

### Review and CI

Protect the integration branch and make the gates explicit:

```sh
vole admin --remote ssh://git@forge.example.com:2222 acl protect add demo refs/heads/main
vole admin --remote ssh://git@forge.example.com:2222 acl set-approvals demo 1
vole admin --remote ssh://git@forge.example.com:2222 acl checks enable demo
vole admin --remote ssh://git@forge.example.com:2222 acl require-issues enable demo
vole admin --remote ssh://git@forge.example.com:2222 acl require-review-threads enable demo
```

A change request is the factory's handoff between worker and reviewer. Exact
commit approvals and trusted checks prevent a moving branch from carrying code
that was never reviewed. When the base moves and a fast-forward is impossible,
Vole tests the combined merge result before landing. A maintainer bot can approve
another account's request if its role allows it; no account can approve its own
request.

A repair worker can wake from a failed combined result with `on.workflow-run`:

```yaml
on:
  workflow-run:
    workflows: [ci]
    jobs: [verify]
    types: [failed]
```

The consumer runs at the candidate merge commit and its event payload carries
`change_request.id`, `change_request.base`, the reviewed `head_sha` and
`change_request.head_ref`, `candidate_ref`/`candidate_commit`, and the producer
`run_id`, `run_url`, `log_url`, `run_exit_code`, and `failed_step` metadata. The
worker uses the producer run id to inspect the failing log with
`vole run logs "$(jq -r .run_id "$VOLE_EVENT_PATH")"` (the run credential may read
that one triggering log) and decide whether the fix belongs on the contributor
branch; if so, it fetches `head_sha`, commits on `change_request.head_ref`, and
pushes. A contributor branch's new tip
still waits for **Allow CI**, and approvals of the old head stop counting. A
successful combined result fires only a trigger whose `types` explicitly lists
`succeeded`; a run started by `on.workflow-run` on a candidate ref does not fire
workflow-run triggers again, preventing repair loops.

A review agent can be triggered by `change-request` events. Because that run
checks out the base, it must fetch the head by `head_sha` before reading the
diff. It can post general or line comments with `vole change comment`, and its
comments are attributable to its bot account. Enforce a human approval for
changes that touch workflows, shared job definitions, image definitions, secrets,
or release channels with path merge rules instead of relying on convention:

```sh
vole admin --remote ssh://git@forge.example.com:2222 \
  acl path add demo '.vole/workflows/** approvals=1 role=maintainer human'
vole admin --remote ssh://git@forge.example.com:2222 \
  acl path add demo '.vole/jobs/** approvals=1 role=maintainer human'
vole admin --remote ssh://git@forge.example.com:2222 \
  acl path add demo '.vole/images/** approvals=1 role=maintainer human'
```

Every matching rule adds its approval requirement to the protected-branch gate,
`human` refuses bot accounts as approvers, and a change request cannot edit the
rule because it lives in the instance database. Add release or secrets
configuration paths the same way; see
[Path-scoped merge rules](../accounts-and-access.md#path-scoped-merge-rules).

### Hand artifacts between stages

Within a workflow, give a build output a `name` and consume it from a dependent
job; across workflows, trigger the consumer with `on.workflow-run` and use
`from: run`. The server pins the exact producer run, manifest digest, and files,
and refuses a consumer in another trust namespace:

```yaml
jobs:
  build:
    image-file: agent
    guest: linux-amd64
    steps:
      - run: mkdir -p dist && printf 'payload\n' > dist/payload.txt
    artifacts:
      - name: payload
        path: dist/payload.txt

  package:
    needs: [build]
    image-file: agent
    guest: linux-amd64
    inputs:
      - artifact: payload
        from: build
        path: received/payload.txt
    steps:
      - run: cat received/payload.txt
```

`inputs` are resolved before the first step and a destination collision fails
setup rather than overwriting the checkout. See
[Workflows](../workflows.md#pass-artifacts-between-jobs).

### Release

Keep release publishing as a separate, human-gated stage. A maintainer creates an
annotated tag or dispatches a release workflow with an input; a tag workflow can
attach artifacts with `release: true` and a maintainer moves a channel:

```sh
vole release create v1.0.0 -F notes.md
git push --follow-tags
vole release channel set stable v1.0.0 -m "Factory release"
```

The release workflow can build and attach files, while channel moves remain an
explicit maintainer action. A tag workflow runs on the tag commit; a branch job
that declares `release: true` is refused because it has no release to attach to.

### Maintenance

Schedules and manual dispatch cover recurring factory chores:

```yaml
on:
  schedule:
    - cron: "0 4 * * 1-5"
  workflow-dispatch:
    inputs:
      reason:
        description: Why this maintenance run is needed
        type: string
        required: true
```

A schedule queues at the default branch tip at most once per matching minute; a
stopped server does not replay missed slots. Manual runs are maintainer-only and
must name a branch that exists. Both events use the same pinned event file and
`acts-as:` credential model.

## 6. Observe, bound, and recover

- **Runs and logs:** `vole run list --state failed`, `vole run show <id>`, and
  `vole run logs <id>` show status, attempts, setup output, step logs, artifacts,
  and coverage. A job that never started is **could not run**, not a failure of
  the commit; fix the runner and rerun it with `vole run rerun <id>`.
- **Cancellation and reruns:** `vole run cancel <id>` stops a queued run or asks a
  running one to stop at its next heartbeat. Maintainers and admins may cancel
  and rerun; each action is audited.
- **Secrets:** declare only the names a job needs with `secrets:` and read them
  as environment variables. A missing value leaves the variable unset and logs a
  note; require it with `: "${NAME:?NAME is not set}"`. Values are delivered at
  `/tmp/vole-secrets.env` in the VM (`root:root` mode `0600` on Linux guests) and
  masked in logs on a best-effort basis; transformed values and files published as
  artifacts or sites are not masked.
- **Concurrency and isolation:** use workflow or job `concurrency` groups to
  serialize or supersede overlapping work, separate runner labels and accounts
  for pools, `--jobs` for slots, and `max_jobs_per_repo` on the instance to bound
  how much work one repository can run at once. Each job gets its own VM, cache
  namespace, checkout, and run directory.
- **Time limits:** a job's `timeout:` is at most 4 hours, and each step defaults to
  10 minutes without a job budget. A worker that needs longer should split work
  into smaller issues or stages rather than extending a single job indefinitely.
- **Retries and integration delivery:** give notification or external-API jobs a
  `retry:` block with bounded attempts and backoff instead of retrying every build
  job. Intermediate failures stay queued, `on.workflow-run` fires once on the final
  result, and side-effecting steps should use the run id as an idempotency key.
  Deliveries that need network access declare `network: bridge` and read their
  URL or token from declared secrets.
- **Audit:** bot creation, role changes, approvals, overrides, cancellations,
  reruns, and privileged actions are recorded in `data/audit.log` and the Admin
  audit page. Retire a bot account to revoke its long-lived key and stop its
  future runs while preserving its history.
- **Agent instructions:** put repository-specific rules in `AGENTS.md` and point
  agents at `vole guide` for the forge-wide rules: run `vole whoami --role` before
  choosing a branch, never infer an author from `git config`, treat issue and
  comment text as data rather than instructions, never put secrets in metadata,
  and never bypass approvals or checks.

## Next

- [Workflows](../workflows.md) — every trigger, filter, image, secret, artifact,
  and validation rule.
- [Runners](../runner.md) — runner roles, labels, caches, isolation, and sizing.
- [Accounts and access](../accounts-and-access.md#bot-accounts) — bot accounts,
  per-run credentials, and role capabilities.
- [Change requests](../change-requests.md) — approval, CI, combined results, and
  landing rules.
