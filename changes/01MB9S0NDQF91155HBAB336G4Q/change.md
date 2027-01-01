---
title: "Add browser/visual tests and UI review workflow"
state: merged
author: keenan
base: main
head: 247650e2e3bec40906bd6bd01fe020b1c3b4b225
head_ref: web-ui-review
closes:
  - 01MB9RZ272KST1SCR5H22P86N8
created: 2027-01-01T23:23:01Z
merged_base: 64fda0a95cc22ececc282b2f151b70480cb9cd5a
merged_head: 247650e2e3bec40906bd6bd01fe020b1c3b4b225
merged_by: keenan
merged_at: 2027-01-01T23:37:26Z
---
## Summary

Adds a real-browser Playwright suite and visual regression checks for the web UI, publishes curated screenshots as a run artifact, and wires the dedicated lemming UI reviewer to run after successful browser checks.

## What changed

- Added `e2e/` with a seeded throwaway `vole serve` fixture, 7 functional browser tests, 4 Playwright visual baselines, and screenshot capture.
- Fixed the textarea autosize CSP violation in `app.js` caught by the browser tests.
- Added `vole run artifacts` and `vole run artifact --output` with scoped job-credential reads over SSH, plus tests and docs.
- Added `.vole/images/web-ui.yaml`, `.vole/workflows/web-ui.yaml`, and `.vole/workflows/ui-review.yaml`.
- Updated `scripts/check-links.py` to ignore vendored `node_modules`.

## Verification

- `go run ./cmd/vole workflow check` (6 workflows)
- `GOTMPDIR=/tmp go test ./...`
- `cd e2e && npm test && npm run test:visual && npm run capture`
- `go run ./cmd/vole help --markdown` matches `docs/cli.md`
- Full verify workflow will run on the branch after push.
