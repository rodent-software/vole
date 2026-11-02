---
author: keenan
created: 2026-11-02T22:24:23Z
reply_to: ""
---
Audited the checklist against the tree rather than against this issue's text, which
predates most of what has landed. Done items are facts with a pointer; the rest are
still open, except the two already decided in the comments above.

### 1. Identity and description — done

- Top-level `name:` / `description:`, and a job `name:` / `description:`, are parsed,
  validated, pinned with the run, and shown on the workflows and run pages
  (`ci/workflow.go`, `server/web/workflows.go`).
- "What a workflow cannot express" exists in the reference, and `docs/workflows.md`
  says jobs are independent and unordered.

### 2. Triggers — done

`on.change-request`, `on.issue`, `on.comment`, `on.schedule`,
`on.workflow-dispatch` with typed inputs, `on.push.paths` / `paths-ignore`, and
negated patterns are all implemented and documented. The event filters
(`mentioned`, `replied-to`, `assigned-to`, `author.name`, `author.role`) came with
them.

### 3. Job graph and execution — open, except one

Still open: `needs:` and outputs; `strategy.matrix`; step `if:`,
`continue-on-error`, and retry; job-level `timeout`; concurrency groups and
cancel-in-progress; workflow-level `env` and defaults; step `env`,
`working-directory`, and `shell`. Reusable workflows (`uses:`) still has no decision
recorded — that one wants one, because "shell in an image" is a real answer and
should be written down either way.

### 4. Inputs, state, and containers — secrets and expressions settled

Secrets shipped in #154, expressions were rejected in the comment above with the
docs to match. Still open: service containers; artifact download between jobs and
artifact names/retention; cache keys and restore/save policy; run summaries and
annotations.

### 5. Deployment and policy — network landed, one item left plus limits

- **Network: done, closed by #159 and in review as #160.** A job declares
  `network: none | bridge`; a `bridge` job is only leased to a runner that advertises
  it, `none` is enforced on any runner, and a local run applies the same rule. Two
  document claims were wrong and are fixed: a job could not ask for a network before
  this, and the workflow format had no way to say it. `verify` and `release` will
  declare the field in a follow-up: the pre-receive validator is the running server
  binary, so a workflow file cannot use a field that server does not know yet.
- Still open: per-workflow or per-job permissions/tokens and OIDC (this is the one
  that blocks a coding agent from writing back with anything narrower than a
  long-lived repository secret); per-job CPU/memory/PID limits, which are the same
  shape as `network:` and worth doing together when someone needs them; environments
  and deploy approvals; notifications or webhooks.

### 6. Documentation and parity — two of three done

- Done: the local-run parity gaps are in `docs/workflows.md` and the reference,
  including that `network:` is not ignored the way triggers and `runs-on` are.
- Done: `docs/workflows.md` links the requeue rule to `docs/runner.md`.
- Open: rerun, cancel, and attempt semantics are only in the UI. The run page has the
  buttons and the log has per-attempt ranges, but nothing documents them, and
  "only a queued run can be canceled" is a rule a reader learns by clicking.

### What I would take next

1. Job-level `timeout` and cancellation of a running job. Small, and the same pair an
   agent needs so a runaway session can be stopped.
2. Per-job tokens (the §5 item). Design it in its own issue: it decides what a job may
   do beyond running, which is a trust question, not a schema one.
3. `needs:` and outputs, if the job graph is still wanted after `network:` showed that
   a single job with a capable image covers most of the cases.
