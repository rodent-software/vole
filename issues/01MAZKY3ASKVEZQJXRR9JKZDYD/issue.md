---
title: "Rename reusable workflows to shared job definitions"
state: closed
author: keenan
created: 2026-12-29T00:41:50Z
assignees:
  - rodent-coder
---
## Goal

The current "reusable workflow" feature is really a single-job template: it requires one job under a `jobs:` map and an artificial `on.workflow-call` interface, and cannot express multi-job reusable workflows. Correct the design/terminology before it is adopted: make these **shared job definitions**.

This is a clean rename/reshape — nothing consumes the new syntax yet, so remove the old callable-workflow shape rather than keeping a compatibility shim.

## New shape

Shared definitions live under `.vole/jobs/<name>.yaml|yml` (flat, like images/workflows) in the library repository.

Library definition example:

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
  runs-on: linux-kvm
  network: bridge
  timeout: 45m
  acts-as: rodent-reviewer
  secrets: [DEEPSEEK_API_KEY]
  steps:
    - run: bash "$VOLE_LIBRARY_ROOT/.vole/agents/review.sh"
```

Caller workflow:

```yaml
jobs:
  review:
    uses: factory/.vole/jobs/review.yaml@<full-40-char-commit-sha>
    with:
      model: deepseek/deepseek-flash
    secrets:
      DEEPSEEK_API_KEY: DEEPSEEK_API_KEY
```

Rules:

- `uses:` references only `.vole/jobs/<flat-name>.yaml|yml` in a public library repository at an exact full commit SHA. Reject `.vole/workflows/...`, traversal/subdirectories, branches/tags/short SHAs, URLs, and malformed repo names.
- The definition root accepts only `version`, optional `name`/`description`, `inputs`, `secrets`, and required `job`. Reject unknown keys, missing `version`/`job`, `on`, `jobs`, triggers, top-level concurrency, multiple job wrappers, and old `on.workflow-call` callable workflow files (old callable workflows should fail with a clear message pointing to `.vole/jobs`).
- `job` uses the existing single-job schema and validation, preserving current restrictions: no nested `uses:`/`with:`, no job-level `concurrency`, and preserve existing `pages:`/named-artifact validation and input/secret/default/limit behavior.
- Caller job keys remain only optional `name`, `uses`, `with`, `secrets`.
- Keep all existing pinning, public-only anonymous resolution, read-only `.vole/` library tree materialization at `$VOLE_LIBRARY_ROOT`, executable-bit preservation, ASCII/portable path checks, size limits, secret alias/source provenance, per-job skip/dependent propagation, landing-gate behavior, local `vole workflow run`, and `vole workflow check` support.

## Rename and terminology

Update user-facing behavior and internal naming consistently:

- docs, examples, comments, CLI help/output/errors, workflow check messages, setup logs, run records/UI labels, and tests should say **shared job definition** / **job definition**, not reusable workflow.
- Replace `on.workflow-call` / callable-workflow concepts with job-definition parsing in an appropriate file/package (e.g. `.vole/jobs`, `ci.JobDefinitionDir`, job-definition resolution/provenance types) while keeping existing run records readable.
- Provenance fields/logs/run page should show the definition source `repo/.vole/jobs/file.yaml@commit` and keep resolved image/secret provenance.
- Do not rename unrelated workflow concepts or break shared-image references.

## Tests and docs

- Update all existing callable/reusable workflow tests to `.vole/jobs` + new root shape.
- Add rejection tests for caller references outside `.vole/jobs`, old `.vole/workflows` callable files/`on.workflow-call`, missing/unknown root fields, missing `job`, nested `uses`/`with`, and job-level concurrency.
- Keep/verify regression coverage for inputs/defaults/secrets mapping, exact commit pinning, public-only source denial, read-only materialization, local run payloads, per-job skips/dependents/landing gate, invariant collisions, path/limit checks, and provenance. Prove validation happens before any queue/forge write.
- Update `docs/workflows.md`, `docs/runner.md`, `docs/guides/software-factory.md`, `docs/cli.md` as needed and verify `mkdocs build --strict` and link checks.
- Run `gofmt`, `go test ./...` (note the pre-existing environment-dependent `server/TestAdminCLIForwardsToRemote` caveat), lint, Windows `go vet`, and docs/link checks.

## Scope

No multi-job reusable workflows, no backward-compatibility alias for old callable workflow syntax, and no unrelated feature work. Do not edit `.vole/**` or `AGENTS.md` unless strictly required.
