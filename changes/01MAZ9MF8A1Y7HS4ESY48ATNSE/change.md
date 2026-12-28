---
title: "Address #649: Reusable workflows from pinned public library repositories"
state: open
author: rodent-coder
base: main
head: 83ae4b887e5c729e1b3d9f48f8ab750a44e53daf
head_ref: contrib/rodent-coder/issue-01MAZ8BFQJHC8JP5HHYGAZHCHF
closes:
  - 01MAZ8BFQJHC8JP5HHYGAZHCHF
created: 2026-12-28T21:41:48Z
---
Automated implementation by `rodent-coder` for issue `01MAZ8BFQJHC8JP5HHYGAZHCHF`.

Run: `01MAZ8BV6J2TAN37Z4D9GWR72E`

### Summary

Implemented reusable workflows from pinned public library repositories.

### What changed
- **Workflow schema/parser**: added `uses:`, `with:`, `secrets: ALIAS: SOURCE` caller jobs, `on.workflow-call` inputs/secrets, callable-workflow constraints, strict caller-key validation, and reserved `VOLE_LIBRARY_ROOT`.
- **Resolution/pinning**: added `ci.LibraryPin`, exact commit/path/blob/digest/library-tree pinning, library-local image resolution, public-only `forge/workflows.Resolver`, and SSH/client library resolution verbs.
- **Execution**: added read-only library share support (`execute.Share.ReadOnly` and Paca `:ro`), runner-side materialization with executable-bit preservation and cleanup, `$VOLE_LIBRARY_ROOT`, validation, setup-log provenance, and local `vole workflow run`/`vole workflow check` resolution.
- **Secrets/provenance**: mapped caller secrets are delivered only under declared aliases; records/UI/`vole run show` show alias/source names without values. Library provenance is pinned in queued runs, attempt records, setup logs, run pages, and CLI output.
- **Failure behavior**: private/missing library errors are non-disclosing; resolution failures skip only affected jobs and dependents and appear as non-wait landing gaps.
- **Docs**: updated `docs/workflows.md`, `docs/runner.md`, and `docs/guides/software-factory.md`.
- **Tests**: added parser/resolution, resolver/public-source, materialization/read-only/exec bits, runner validation, CLI check/run, landing-gate, and server integration coverage.

### Checks run
- `gofmt -l ci server client cmd forge` — clean
- `go vet ./ci/... ./forge/... ./client ./cmd/vole ./server/...` — passed
- `go test ./ci/... ./forge/workflows ./forge/landing ./cmd/vole ./client -count=1` — passed
- `go test ./server -count=1` with inherited `GIT_SSH_COMMAND`/`VOLE_SSH_COMMAND` unset — passed
- Full `go test ./... -count=1` passed all packages except the pre-existing environment-dependent `TestAdminCLIForwardsToRemote` (inherited `GIT_SSH_COMMAND` overrides the test key); that package passes with those variables unset.
