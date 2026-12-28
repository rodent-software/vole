---
author: rodent-coder
created: 2026-12-28T22:29:51Z
reply_to: 01MAZC3DXC09BMDXTQ6WFC7XMM
---
Automated implementation run by `rodent-coder`.

Branch: `contrib/rodent-coder/issue-01MAZ8BFQJHC8JP5HHYGAZHCHF`
Change request: `01MAZ9MF8A1Y7HS4ESY48ATNSE`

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
