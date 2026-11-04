---
author: keenan
created: 2026-11-04T17:07:15Z
reply_to: ""
---
Audited against the tree again. Since the last comment, the three items it named as
next have landed:

- #161 gave a job its own `timeout:`.
- #162 lets a maintainer stop a run that is already going.
- #165 and #173 gave a job a per-run credential through `acts-as`.

There were no open sub-issues or change requests from this tracker before this
pass; #183 and #184 are the two filed now. Here is what is left and the decision
for each, so the checklist can be read as a decision rather than a to-do list.

### 1. Identity and description — done

The fields are parsed, validated, pinned, and shown on the workflow and run pages.
The reference has "What a workflow cannot express" and `workflows.md` says a pushed
run has no ordering between jobs.

### 2. Triggers — done

`on.change-request`, `on.issue`, `on.comment`, `on.schedule`,
`on.workflow-dispatch`, `on.push.paths`/`paths-ignore`, and negated patterns are in
the format, with the event filters. Nothing to decide.

### 3. Job graph and execution — decided, nothing to build now

- **`needs:` and outputs — defer, not next.** A job is its own queued run with its
  own checkout, and there is no artifact transfer between runs. `needs` before
  that would only serialize failures, not let a later job reuse a build. Revisit
  when a real workflow has a build that a second job must consume.
- **`strategy.matrix` — reject as a non-goal.** A matrix multiplies queue rows and
  adds a second expansion layer to a format whose one unit is a container. A loop
  in the shell does the same work, and a job that needs two toolchains puts both
  in its image.
- **Step `if:`, `continue-on-error`, retry — reject as non-goals.** The first line
  of a `run:` is already `if`, `for`, or `until`; `continue-on-error` is `|| true`,
  and a retry is a loop. Typed fields here would be the second language the
  expressions decision rejected.
- **Job-level `timeout:` — done** (#161).
- **Concurrency groups and cancel-in-progress — defer.** The two cases that matter
  today are covered: a push cancels superseded queued runs, and #162 stops a
  running one. A named group that serializes two deploys belongs with the deploy
  work, not the job format.
- **Reusable workflows or composite steps (`uses:`) — reject as a non-goal.**
  Reuse is an image: a definition under `.vole/images` or a published image is the
  shared unit, and a job runs the steps it declares. The reference already says
  this; recording it here makes it a decision rather than an omission.
- **Workflow-level `env`, step `env`, `working-directory`, `shell` — reject as
  non-goals.** A step can export a variable or `cd` at the top of its `run:`. Job
  `env` is the container's environment, which is the only scope with a boundary. A
  workflow-level value would be copied into every job, and a step-level one would
  restate the lines the step already writes. `/bin/sh -c` is the one shell the
  image must have; a different shell is something the step invokes.

### 4. Inputs, state, containers

- **Secrets — done** (#154).
- **Expressions — rejected** in the comment above.
- **Service containers — adopt; filed as #184** with a design. It is the largest
  remaining gap for ordinary CI: a test that needs a database currently has to
  carry it in the job image.
- **Artifact download between jobs, artifact names and retention — defer with
  `needs`.** A run is one job, so there is no later job to receive the file. Base
  names already name an artifact and a collision is refused; retention is an
  instance policy, not something a workflow has needed.
- **Cache key, restore keys, save policy — reject as a non-goal.** `/cache` is a
  directory the runner mounts. A step keys it by writing under a path it chooses,
  and the runner bounds it. A key API would duplicate what `env` and the image
  already do.
- **Run summaries and annotations — defer.** The exit code, the step log, and the
  artifacts are the summary today. An annotation is a UI feature and can wait for a
  workflow that has something to say beyond its log.

### 5. Deployment and policy

- **Network — done** (#159, #160). The repository's own `verify` and `release`
  workflows still rely on the runner flag instead of declaring `network: bridge`;
  that is a one-line follow-up, not a format gap.
- **Per-job permissions and tokens — done through `acts-as`** (#165, #173). The
  account's role is the permission, and the credential dies with the run.
- **OIDC — defer.** `acts-as` is the credential Vole gives a job. OIDC is
  federation to a cloud provider, which is a different trust design and no
  workflow has asked for it. If a deploy needs it, it belongs with environments.
- **Environments, protection rules, and deploy approvals — adopt, next after
  #184.** A tag publishes automatically today; this is the remaining safety gap.
  It should reuse the approval path code already has rather than add a second gate.
  I will file it once #184 has a shape, because it changes the lease and approval
  path, not only the schema.
- **Per-job CPU, memory, and PID limits — defer.** The runner flags work, and a
  job-level field would use the same capability/lease mechanism as `network:`.
  Wait for a workflow that needs it.
- **Failure notifications or webhooks — defer.** Watching the run list is the
  current answer. A webhook needs delivery, retry, and a secret story, which is
  larger than the trigger and not blocking anything.

### 6. Documentation and parity — closed by #183

Change request #183 adds the attempt and rerun paragraph to `docs/workflows.md`:
what an attempt is, the five-attempt cap, and what rerun does. Cancel was already there, the local-run parity gaps
and the requeue link are in the same page, and `docs/cli.md` already documents
`run cancel` and `run rerun`. That closes the last item in this section once it
lands.

### Tracking

- #184 is the adopted item to build next.
- The deploy-approval item is adopted after it, and gets its own issue when #184
  has a design.
- The rejected items are not getting issues. If one becomes real, it starts from a
  workflow that cannot be written, not from this checklist.
