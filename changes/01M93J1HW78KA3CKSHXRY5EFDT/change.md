---
title: "Paca executor: network modes and VM limits"
state: closed
author: keenan
base: main
head: 0c256fcfbbc4663dd0fb3f718e72ee5ce29bbe36
head_ref: feat/paca-network-limits
created: 2026-12-05T16:54:20Z
---
Phase 1 of the Tart-parity plan: the Paca executor now reports and enforces the
network and resource settings it can actually provide.

- `Capabilities` reports `Network: true` and `Limits: true`; services remain
  false.
- `Start` passes the job's resolved network mode to `paca create --network`.
  Empty is treated as `none`, matching the runner's default.
- `Spec.Memory` and `Spec.CPUs` become `--memory` (MiB) and `--cpu` on create.
  The size parser accepts the usual binary and decimal suffixes.
- A Paca runner now carries `--container-memory` and `--container-cpus` into
  the VM settings.
- Help and `docs/runner.md` describe the new behaviour; `docs/cli.md` is
  regenerated.

Verification: `go test ./ci/execute/paca ./ci/agent ./ci/container ./cmd/vole`
passes, including a fake-CLI test that asserts `--network none`, `--memory
2048`, `--cpu 2`, and the capability set. The Paca side is Paca #43.

Refs 01M92FQ9DWT0P1SDR6DS6RCKNB.
