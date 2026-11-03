---
title: "Let a job declare the network it needs"
state: merged
author: keenan
base: main
head: 0b9b10f693fcd7bd28554cf96fa592422739e3d5
head_ref: 01M6F5SM9H96J8GDH4VP7P9FCG-job-network
closes:
  - 01M6F5SM9H96J8GDH4VP7P9FCG
created: 2026-11-02T22:25:38Z
merged_base: 390e3404503477342ae434ef92e9ceb2729b7218
merged_head: 2bc0ae74b95c20066d4e1f8edd2446297277e458
merged_by: keenan
merged_at: 2026-11-03T00:26:29Z
---
## What

A job declares the isolation it needs:

```yaml
jobs:
  fetch:
    image: golang:1.27-bookworm
    network: bridge
```

`bridge` asks for a network, `none` withholds one, and a job that says nothing
keeps the runner's own setting, so no existing workflow changes behaviour.

The request is pinned with the run and matched at the queue: a `bridge` job is only
leased to a runner that advertises the capability, so it waits for a capable machine
instead of failing on one that never could. The runner applies the job's request to
its container, which means a bridge runner withholds the network from a job that
asked for none. `vole workflow run` applies the same rule and refuses a `bridge` job
when it was started without `--container-network bridge`, so the local answer stays
the CI answer.

## Why

The choice was a runner flag, so one job needing the network gave it to every job on
that machine, and a job that needed one could be silently queued onto a machine that
had none. `docs/runner.md` already claimed "add `bridge` only when a job needs it",
which nothing could express. This closes the network item in #138 §5.

## Shape of the change

- **Format** (`ci/workflow.go`): `Job.Network`, `ValidNetwork`, validated at push.
- **Queue** (`ci/runs`): pinned `network` column with the additive migration the
  queue already uses; the lease filter is `r.network <> 'bridge' OR ? = 'bridge'`, so
  an unspecified or `none` job matches every runner.
- **Server** (`server/ci.go`, `server/ssh/runner.go`): the request travels to the
  queue and to the lease.
- **Runner** (`ci/agent`): the capability goes with every lease; `networkFor` applies
  the job's request and refuses a `bridge` job it cannot provide.
- **Local run** (`cmd/vole`): the same rule, with a message naming the flag.
- **UI**: the workflows page shows what a job asks for, the run page shows what the
  run declared.
- **Docs**: `docs/workflows.md`, the reference's `network` section and field table,
  and `docs/runner.md` — including removing the two claims that a job could already
  ask for a network.

## Not in this change

- `verify.yaml` and `release.yaml` would normally declare `network: bridge` here, but
  the instance validates a pushed workflow with the binary it is running, and that
  binary does not know the field yet. They follow in a second change once the
  instance and its runner run this build.
- Per-job CPU, memory, and PID limits. Same shape, separate field.
- Priority for a `bridge` job waiting on a capable runner.

## Checks

- `go build ./...`, `go vet ./...`, `gofmt -l .` clean.
- `vole workflow run verify` passes in the pinned image (format, vet, build,
  licenses, govulncheck, packages, links, race tests). The local run of that workflow
  used the default bridge network, which this change leaves alone for a job that does
  not declare one.
- New tests: `TestJobNetworkIsParsedAndValidated` (format),
  `TestNetworkDecidesWhichRunnerMayTakeAJob` (lease, including that a bridge job is
  never handed to a closed runner even when it is the oldest),
  `TestNetworkForUsesTheJobsRequest` (runner application and refusal),
  `TestWorkflowRunAppliesTheJobsNetwork` (local parity, both directions).

Closes #159.
