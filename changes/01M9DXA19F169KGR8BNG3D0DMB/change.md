---
title: "Stop the runs page drawing its error count as a flash"
state: merged
author: keenan
base: main
head: 6018339a4e21fe09a057b49bf1114dbfaef79242
head_ref: fix-runs-error-banner
closes:
  - 01M9DX25CRQHN1F2SPNZ0PXPS4
created: 2026-12-09T17:23:36Z
merged_base: 7b2dd7445dfcd3134efc3134838749039f635a3a
merged_head: 6018339a4e21fe09a057b49bf1114dbfaef79242
merged_by: keenan
merged_at: 2026-12-09T17:35:21Z
---
## What this fixes

A repository whose runs include any in the `could not run` state drew that
count as a red banner above its own header on the Runs tab. `runsListView`
embeds `Page`, and the chrome renders `Page.Error` — a string — as a flash.
The view also declared its own `Error int` for the count of runs that could not
run, which shadowed the string, so `{{if .Error}}` saw a non-zero count and
drew the number.

The count is now `ErrorCount`, and the `Could not run` chip loads from it. The
runs page can still show a real `Page.Error` message, which the shadowing had
also made impossible.

## Why the tests missed it

The runs template tests stand a `map[string]any` in for the page. A missing map
key renders as no banner whatever the view calls the field, so a count under any
name produced the same output. The new test renders the real `runsListView` with
the count set and no message, and fails on the old field name with the banner
the screenshot showed (`<div class="flash bad">12</div>`).

## Verification

- `gofmt -l .` clean, `go vet ./...`, `go build ./...`
- `CGO_ENABLED=1 go test -race -count=1 ./...` passes
- `scripts/check-install.sh`, `scripts/check-deploy.py`, `scripts/check-links.py`
- generated CLI reference matches `docs/cli.md`
- docs build with `mkdocs build --strict`
- `govulncheck@v1.9.0 ./...` reports no reachable vulnerabilities
- `vole workflow check` reports the workflows valid

`vole workflow run verify` was attempted but could not complete on this
machine. Its copy-in step tars the whole working tree into the guest, including
the untracked, gitignored `dist/` build output (858 MB), and the guest ran out
of space; with that parked outside the checkout the run reached the
`govulncheck` step, which the guest killed while the host had ~200 MB free RAM.
Every verify step above was then run individually in the working tree instead.

Checked but not covered by any automated step: rendering the Runs tab of a
repository with `could not run` runs, which now draws the counts without the
banner.
