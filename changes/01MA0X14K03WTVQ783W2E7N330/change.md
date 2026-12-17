---
title: "Add matrix expansion to workflows"
state: open
author: keenan
base: main
head: 9a62be7e068411ba19f3dfe5cbd009a4181608ba
head_ref: matrix-workflows
closes:
  - 01MA0VC10404NZWEK7Y5ZNK2TC
created: 2026-12-17T02:24:19Z
---
Implements #489 by adding static matrix expansion to workflow jobs.

## What changed

- A job may declare `matrix` as an ordered list of named cases with typed overrides for `platform`, `architecture`, `image`, `image-file`, `runs-on`, `network`, `timeout`, `env`, and `description`.
- Matrix cases expand during `ci.Parse` into ordinary `ci.Job` values with keys like `paca@linux-amd64`. `BaseID`/`Variant` preserve the family and case, and `BaseJobID()`/`JobGroup()` expose it to the queue and CLI.
- Runs pin `JobBase` in the queue database (schema version 4 with migration) so the family survives reruns and old rows fall back to `Job`.
- Existing queue, scheduler, guest leasing, image pinning, attestations, combined-result reuse, cancellation, and required-check gate now operate on one run per variant. The gate requires every variant.
- Local runs understand `--job <family>` and `--job <family>@<case>`. Broad selections skip variants this host cannot boot with a note; explicitly selecting an unavailable variant still refuses. Sandbox names sanitise `@`.
- Guardrails: max 16 cases/job, expanded jobs count toward the 50-job workflow limit, duplicate/bad case names rejected, unknown case fields rejected, matrix `pages` limited to one case, and `release: true` rejected on multi-case matrices.
- Documentation updates the workflow reference, limits table, local-run behavior, context note, and unsupported-features list.

## Verification

- `gofmt -l .` (clean), `CGO_ENABLED=0 go vet ./...`, `CGO_ENABLED=0 go build ./...`, `vole workflow check`
- `CGO_ENABLED=1 go test -race -count=1 ./ci ./ci/runs ./forge/landing`
- Targeted race tests for `./server` matrix queue/gate and `./cmd/vole` local matrix selection
- `CGO_ENABLED=0 go test ./... -count=1` passed all packages before the server package; the full `./server` suite hit timeout failures under load on this machine, and those failing tests pass when run individually.
- Did not run `vole workflow run verify` (requires Paca guest assets/network).
