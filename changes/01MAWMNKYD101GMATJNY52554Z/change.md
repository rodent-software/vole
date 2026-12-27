---
title: "Add pinned artifact handoff between jobs and workflows"
state: merged
author: keenan
base: main
head: 076a76e1418f3a91d4d81568cc23cb230c25ae42
head_ref: feature/artifact-handoff
created: 2026-12-27T20:56:57Z
merged_base: 67b862f4f4d4ca9972c5533097b46d2cfcfb416f
merged_head: 076a76e1418f3a91d4d81568cc23cb230c25ae42
merged_by: keenan
merged_at: 2026-12-27T21:22:23Z
---
Add named, immutable artifact sets and pinned inputs for CI handoff.

## Workflow syntax

- `artifacts` declarations accept an optional globally unique `name`, grouping
  matched files into an immutable artifact set with a canonical manifest digest,
  preserved permissions, and the same per-run object quotas.
- Jobs accept `needs` (scalar or list) and `inputs`:
  - `inputs[].artifact` names the producer set.
  - `inputs[].from` names a producer job in the same workflow (also required in
    `needs`) or `run` for the triggering `on.workflow-run` run.
  - `inputs[].path` is a new destination in the checkout; single-file sets land
    at the exact path, multi-file sets extract preserving manifest relative paths.
- Add `on.workflow-run` with `types` (`succeeded` default, `failed`, `canceled`),
  and optional `workflows` and `jobs` filters. Triggered consumers run at the
  producer's exact commit, ref, branch/tag, and trust namespace.
- Dependencies are gated in the queue: dependents wait for successful `needs`,
  and a failed/canceled/error dependency cancels queued dependents with a
  deterministic `dependency:<job>` actor.

## Execution and provenance

- Runs pin full artifact declarations, needs, inputs, and the triggering run.
- At lease time the server resolves inputs to exact producer run/attempt
  manifests, refuses cross-trust-namespace handoff, same-repository-only, and
  persists input pins so requeues reuse the same bytes.
- The runner fetches pinned inputs over the existing authenticated transfer
  protocol, verifies size/SHA-256, preserves executable bits, materializes them
  before the first step, and refuses checkout/symlink/input destination
  collisions.
- Artifact sets are recorded in SQLite with manifests, used as GC roots
  alongside flat run artifacts, and exposed on the run page and `vole run show`.
- Local `vole workflow run` refuses jobs that declare artifact inputs.
- Finished runs are queued in a durable `run_dispatch` table so workflow-run
  triggers survive a server restart.

## Tests and docs

- Workflow validation tests for needs, cycles, inputs, duplicate names, and
  workflow-run filters.
- Store tests for dependency gating, cancellation cascades, artifact sets,
  pins, GC roots, and dispatch rows.
- Client transfer download verification tests.
- Agent validation/manifest/materialization tests.
- End-to-end server tests for intra-workflow handoff (including executable
  materialization and page provenance) and cross-workflow `workflow-run` handoff.
- Workflow, runner, and software-factory documentation updated.
