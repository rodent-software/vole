---
title: "Put job execution behind an interface"
state: merged
author: keenan
base: main
head: de3eec162f93a697575c8bc756bd496fe4020376
head_ref: runner-execution-interface
closes:
  - 01M8Z2M9PVKPNH923S3VJ5FR5E
created: 2026-12-03T23:09:32Z
merged_base: f784d769b5bf2409106a545951fc088a416503f6
merged_head: de3eec162f93a697575c8bc756bd496fe4020376
merged_by: keenan
merged_at: 2026-12-03T23:25:37Z
---
Job execution is now behind `ci/execute.Executor`, which is the seam a
virtual-machine backend needs. This lands the interface and the container
implementation of it; a Tart backend lands on top.

**The interface** (`ci/execute/execute.go`):

- `Executor` — `Capabilities`, `Probe`, `Prepare`, `Start`, `Reconcile`, `Prune`.
- `Sandbox` — one job's environment: `Exec`, `StopJob`, `Stop`, `ServiceLogs`.
- `Capabilities` — what a backend can honour: a network, services beside the job,
  resource limits, and whether steps run as root. A job that asks for more is
  refused before anything starts, which is the check that has to be stated in
  terms of the backend rather than of a container flag.
- `Runner` — the lease, as an executor sees it: `Run` for a long command, `Beat`
  for a waiter. This is what lets a backend pull or build for an hour without
  going quiet, and it is why `Prepare` needs no knowledge of heartbeats.
- `Spec`/`Share`/`Service` — the job in workflow terms rather than runtime terms:
  the job tree, the cache and event shares, the secrets file, the network mode,
  limits, and services. A share states one guarantee only ("the host directory is
  visible and writable at this path for the length of the job"), which is what a
  bind mount and a virtiofs share can both keep.
- `SecretsEnv`, `StepScript`, `MaxServiceLogBytes` — the parts of step execution
  that must not differ between backends. Two renderings that disagreed about
  quoting would be a secret that leaks depending on which executor ran a job.

**What moved.** `ci/container` now owns everything a caller used to orchestrate:
the per-attempt network, the service containers, their log collection, the
stale-container and stale-network reclamation, and the image build and prune
coordination (including one build per digest, with waiters keeping their lease
through `Runner.Beat`). `ci/agent/sandbox.go` keeps only what the runner decides
— the network policy against `Capabilities`, the run labels, and the attempt name
— and `newRunnerBox` is the single place a second backend is added.
`ci/agent/build.go` is gone: it was the container backend's job.

`vole workflow run` uses the same executor, so a local run and a pushed run still
execute a step the same way, and the local run lost its own copy of the
orchestration.

**Unchanged on purpose.** The isolation flags (`--cap-drop ALL`,
`no-new-privileges`, `--init`, the `/tmp` tmpfs, `--pids-limit`, `--userns`), the
service-stop ordering that keeps a database's log, the label scheme a restarted
runner reconciles on, and the image build and prune policy. `container.Build` was
removed because nothing outside the backend used it after the move.

**Verification.** `vole workflow check`, then `vole workflow run verify` in the
repository's own verify image: formatting, vet, build, the macOS and Windows
builds, licenses, govulncheck, the install and deployment files, links, the CLI
reference diff, the docs build, and the race test suite all pass. New tests drive
the backend through the interface with a fake runtime on `PATH`: capabilities,
prepare-then-cache, two slots sharing one build, a failed build failing its
waiters, service and job ordering, the network mode being applied, the runner pid
label, service logs before stop, reconcile skipping a live sibling, and prune
giving way to an image in flight.

The image and workflow schema do not change, so `docs/cli.md` is untouched. The
only documentation change is a `## Execution backends` section in
`docs/runner.md` and the package table plus CI-isolation paragraph in
`ARCHITECTURE.md`.

Part of #356: the macOS/Tart backend (#356) is now a new package implementing this
interface, not a change to the runner.
