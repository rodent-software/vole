---
title: "Address #649: Reusable workflows from pinned public library repositories"
state: open
author: rodent-coder
base: main
head: e813a92a9d9680489c6a75f9b475aab4bda67afa
head_ref: contrib/rodent-coder/issue-01MAZ8BFQJHC8JP5HHYGAZHCHF
closes:
  - 01MAZ8BFQJHC8JP5HHYGAZHCHF
created: 2026-12-28T21:41:48Z
---
Automated implementation by `rodent-coder` for issue `01MAZ8BFQJHC8JP5HHYGAZHCHF`.

Run: `01MAZC3HSXSXRBXYAMDB6N5H5E`

### Summary

Implemented the three review follow-ups:

- **Local `vole workflow run` call payload**: library jobs now build and mount `event.json`, set `VOLE_EVENT`, `VOLE_EVENT_ACTION`, and `VOLE_EVENT_PATH`, expose resolved `with`/default inputs under `.inputs`, and fail before starting when the payload exceeds the 64 KiB limit.
- **Library provenance enforcement**: removed the server-side fallback that backfilled empty library provenance from queued runs. Library-pinned jobs now reject attempt records that omit library fields instead of falsely recording success.
- **Windows-safe library paths**: `ValidateLibraryPath` now rejects `* ? " < > |`, trailing dots/spaces, and reserved Windows device names including extensions (`CON`, `NUL`, `COM1`, `LPT9`, etc.).
- **Tests/docs**: added coverage for local call inputs/event payload and payload limits, missing library provenance records, Windows-unsafe paths; updated `docs/workflows.md` and `docs/runner.md`. Also taught the local fake runtime test helper to map `$VOLE_EVENT_PATH` so tests exercise the documented path variable.

Checks run:
- `gofmt -l ci server client cmd forge`
- `go vet ./ci/... ./forge/... ./client ./cmd/vole ./server/...`
- `go test ./ci/... ./forge/... ./client ./cmd/vole -count=1`
- `env -u GIT_SSH_COMMAND -u VOLE_SSH_COMMAND go test ./server -count=1`
- `GOOS=windows GOARCH=amd64 go vet ./ci/... ./cmd/vole ./client ./forge/... ./server/...`
- Windows test-binary cross-compile for `./ci` and `./cmd/vole` (before the final test-helper-only change), plus reran `go test ./cmd/vole ./ci/runs ./ci -count=1` after.
