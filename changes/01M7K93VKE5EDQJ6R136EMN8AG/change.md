---
title: "Tighten the run page's logs and summary cards"
state: merged
author: keenan
base: main
head: 8015a72b322328c3c5b8c3b5f8ca6fcd17c57695
head_ref: run-page-log-accordion
created: 2026-11-16T22:54:45Z
merged_base: e653853a52ede660a589caeddd1bf46d5101f853
merged_head: 8015a72b322328c3c5b8c3b5f8ca6fcd17c57695
merged_by: keenan
merged_at: 2026-11-16T22:59:08Z
---
## What

- Restore per-step logs on the run page as a collapsible accordion. The tab bar hid every step's output behind one shared pane; each step now loads its own byte range when it is opened.
- Open the step a reader should land on (the first failure, otherwise the first step with output), and fall back to the attempt's full log when a record has no per-step ranges.
- Stop stretching the summary cards to the height of the tallest card.
- Trim the card subtext: the workflow card links its title without repeating the file path, "acted as" and "reported by" lose their trailing explanation, only a green run that does not gate a branch says why, and queue wait reads "before it started".

## Why

The earlier run page read as a stack of collapsible step logs; the tab redesign made a finished run's output harder to scan. The summary cards also carried filler text (the positive "counts as a check" line and a duplicated workflow path) and stretched to one height, leaving empty space under the shorter cards.

## Implementation

- `server/web/templates/run.html`, `server/web/static/vole.css`, `server/web/static/app.js`: accordion markup and styles, plus the live whole-attempt log tailer.
- `server/web/runs.go`, `server/routes.go`: drop the unused `/runs/{id}/steps` fragment and the tab-only view fields; keep per-step log ranges and add the full-log fallback.
- Tests updated in `server/web/runs_template_test.go` and `server/integration_test.go`.

## Verification

- `gofmt` clean; `go build ./...`
- `go test -tags sqlite_fts5 -count=1 ./server/web/ ./server/`
- `vole workflow check`
- `vole workflow run verify --job verify` (all 11 steps passed)
