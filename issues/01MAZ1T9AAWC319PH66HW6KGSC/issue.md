---
title: "Shared image definitions from pinned repository references"
state: closed
author: keenan
created: 2026-12-28T19:25:10Z
assignees:
  - rodent-coder
---
## Goal

Let workflows use image definitions from another repository at an immutable commit so that repositories can share images such as a factory agent image instead of copying `.vole/images/agent.yaml`.

## Syntax

Keep the existing local form unchanged:

```yaml
image-file: go
```

Add a reference form (mapping, parsed with the same strict known-fields rules as the rest of a workflow):

```yaml
image-file:
  repo: factory
  path: .vole/images/agent.yaml
  ref: 0123456789abcdef0123456789abcdef01234567
```

Validation rules:

- `repo` is a repository name, not a URL/path. Reject path separators/traversal/invalid characters.
- `path` is relative to the source repository root and must name a flat `.yaml` or `.yml` file directly under `.vole/images/` (same layout rule as local image definitions). Reject traversal, subdirectories, and non-image paths.
- `ref` must be a full-length commit SHA (40 lowercase hex characters). Reject branches, tags, short SHAs, and mutable refs.
- Unknown keys in the mapping are errors.
- Keep `ImageFile` behavior for local refs unchanged so existing definitions/records/caches do not churn.

## Resolution and pinning

- Resolve the source repository at the exact commit to its image definition content.
- Validate the definition with the existing PacaFile/image parser and reject a missing repository, inaccessible repository, missing commit, missing file, invalid definition, or platform/guest mismatch with clear errors.
- Resolve at queue time (and in `vole workflow check` when repository context/forge access is available) and pin the resolved definition text and its digest into the queued job, just like local image definitions are pinned today. The runner must execute the pinned bytes; it must never re-resolve `ref` or fetch a mutable branch/tag.
- Do not expose file contents in error messages. Enforce repository read access if private repositories/ACL state calls for it; a public caller must not be able to use an inaccessible private repository as an image source through logs.
- Show provenance for referenced images: record which repository/path/commit supplied the definition and display it in run/setup output or the run page (at minimum `repo:path@commit` alongside the resolved image digest). Keep existing local-image behavior/provenance intact.

## CLI and UI

- `vole workflow check` accepts the mapping, validates syntax strictly, and resolves remote references when it can use the configured remote/forge; report clear, actionable errors when resolution is unavailable.
- Pre-receive/push validation must not reject a valid remote reference solely because it is cross-repo, and must still reject malformed syntax locally.
- Update `docs/workflows.md` and related image docs with the reference syntax, pinning guarantees, validation/access rules, and an example.
- Update run/UI rendering if needed so referenced image provenance is visible without breaking existing run records.

## Acceptance tests

Add tests covering at least:

- local `image-file: go` still parses, resolves, pins, and renders exactly as before;
- valid cross-repo mapping resolves at the exact commit, pins `ImageDefinition` and `ImageSHA`, and rejects same path at a different commit producing different bytes;
- mapping rejects mutable refs, short SHAs, traversal/subdirectory paths, bad repo names, unknown keys, missing repo/commit/file, invalid PacaFile, platform/guest mismatch;
- queue/integration test proving the queued/leased job carries the pinned referenced definition and digest;
- resolver/CLI behavior and provenance display;
- existing tests and `go test ./...`, lint, Windows `go vet`, and docs build pass (note: an unrelated local SSH-admin test may fail in a restricted VM; report it rather than changing unrelated code).

## Scope

Do not implement reusable workflows (`uses:`/`workflow-call`), shared policies, shared secret scopes, branch/tag resolving, or auto-updating pins in this issue; those are follow-up issues. Do not edit `.vole/**` or `AGENTS.md` unless strictly required.
