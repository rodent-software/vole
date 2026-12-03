---
title: "Put job execution behind an interface so a VM backend can be added"
state: closed
author: keenan
created: 2026-12-03T23:07:59Z
labels:
  - ci
assignees:
  - keenan
---
Job execution is container-shaped all the way up into the runner. `ci/agent`
creates the network, starts the services, starts the job container, and calls
`*container.Container` directly; `ci/agent/sandbox.go` holds concrete
`*container.Container` and `*container.Network` values, and `cmd/vole/workflowrun.go`
does its own copy of the same orchestration. The only abstraction is
`container.Config.Runtime`, a string naming one of three flag-compatible CLIs.

That seam is enough for docker/podman/nerdctl and not enough for anything whose
execution surface is not a container: a macOS guest (Tart, #356), a Windows
guest, or a Linux microVM. Those disagree with a container about nearly
everything — no `--pids-limit`, no `--userns`, no `--tmpfs`, no `--cap-drop`, no
`--volume`, and no `docker exec` — so adding one today means either teaching
`RunArgs` about VMs or forking the runner.

This is the interface that was asked for in #356's design decision ("the remaining
work is making the runner able to drive a macOS VM behind the same
step-execution boundary it already has for containers"), done as its own change so
the Tart backend lands on top of it rather than inventing it.

Scope:

- a new `ci/execute` package holding `Executor`, `Sandbox`, `Spec`, `Share`,
  `Service`, `Capabilities`, `Image`, and the `Runner` hook a backend uses to keep
  a lease alive during a long pull or build;
- `ci/container` implements it, taking over the per-attempt orchestration
  (services, the private network, the job, stale-work reclamation) that was in
  `ci/agent` and `cmd/vole`;
- `ci/agent` and `vole workflow run` speak only the interface, so a second backend
  is added in one function (`newRunnerBox`) and one package.

Not in scope: a Tart backend, a job field for the guest OS, or any change to the
image and workflow schema.

Acceptance criteria:

- `ci/agent` and `cmd/vole` no longer reference `container.Container`,
  `container.Network`, `container.Mount`, or the container flags, except where a
  flag is parsed.
- A job that asks for a network or for services is refused up front against the
  backend's declared capabilities, not against a container flag, so the same check
  is correct for a backend whose network is not a container network.
- The container backend is unchanged in behaviour: same isolation flags, same
  service log ordering, same stale-container and stale-network reclamation, same
  image build and prune policy.
- `vole workflow check` and `vole workflow run verify` pass.
