---
title: "Paca executor: pull and prepare registry images"
state: closed
author: keenan
base: feat/paca-network-limits
head: 8e131276c38044703f8df1897806713e86bf731d
head_ref: feat/paca-image-pull
created: 2026-12-05T16:56:07Z
---
Phase 2 of the Tart-parity plan: `image:` is a registry reference, not a
precondition that someone has already pulled and prepared it on this Mac.

- `Prepare` still uses a local image by name or reference when it exists. If a
  local image is not prepared, it prepares it in place.
- Otherwise it pulls the reference with `paca image pull --name <stable-name>`
  and runs `paca image prepare <name>`. The name is derived from the reference,
  so a later job with the same reference reuses the result.
- The pull and prepare commands run through `execute.Runner`, so a long image
  preparation keeps the job's lease alive and reports cancellation correctly.
- Local workflow runs use the same path.
- Help, `docs/runner.md`, `docs/workflows.md` and `docs/cli.md` no longer say a
  registry image must already be local. Image-file definitions remain the next
  phase.

Verification: `go test ./ci/execute/paca ./ci/agent ./cmd/vole` passes. The
Paca executor test now asserts that a registry reference issues both the pull
and prepare commands under the stable name.

This is stacked on #438 (phase 1) and should land after it.

Refs 01M92FQ9DWT0P1SDR6DS6RCKNB.
