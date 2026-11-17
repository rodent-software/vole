---
title: "Polish the run page's summary cards and live logs"
state: merged
author: keenan
base: main
head: 22e290b01911a1b71765c6cb7a7e4812a61f2235
head_ref: run-summary-card-uniformity
created: 2026-11-17T01:34:54Z
merged_base: 8015a72b322328c3c5b8c3b5f8ca6fcd17c57695
merged_head: 22e290b01911a1b71765c6cb7a7e4812a61f2235
merged_by: keenan
merged_at: 2026-11-17T01:40:35Z
---
## What

- The run summary cards are uniform: the grid stretches them to one row height, values share one type scale, and notes are pinned to a shared bottom baseline. A `<strong>` inside a note no longer inherits value size, and linked values (the commit SHA and the workflow title) inherit the value's size and colour instead of rendering as differently styled links.
- The Environment card's note is just the container runtime (`via podman`). The image name, digest, and network repeated the row and pushed the runtime out of sight; services still get their own note when a run declares them.
- The Workflow card keeps the linked title and `reported by`, without repeating the workflow file path.
- Live runs no longer render a separate `Job output` pane above the steps. It duplicated every step's log. The running step's own accordion entry now opens and tails its byte range; when the step ends the page reloads to open the next running step, or becomes the finished run. A reader who expands another step is left where they are. Finished runs, and records without per-step ranges, render as before.

## Why

The summary row is meant to be scanned: same heights, same type scale, one fact per card. The live page duplicated the running step's bytes in the job-output pane and again when the step was expanded; tailing the step itself removes the copy without losing the live view.

## Implementation

- `server/web/templates/run.html`, `server/web/static/vole.css`: card layout and typography, the environment and workflow notes, the live step entry.
- `server/web/static/app.js`: tail the running step's byte range; reload on `X-Step-Final`, retry between steps, and stop following when another step is opened.
- `server/web/runs.go`: open the running step while live, and keep the full-log fallback for records without per-step ranges.
- Tests: `server/web/runs_template_test.go` and `server/integration_test.go`.

## Verification

- `go test -tags sqlite_fts5 -count=1 ./server/web/ ./server/`
- Checked against a live branch run: the page opened on the running step with one live pane and no `Job output`; after the run finished it had no live markers and the first step opened with its recorded log.
