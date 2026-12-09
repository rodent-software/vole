---
title: "The run page rebuilds its step rows on every update"
state: closed
author: keenan
created: 2026-12-09T22:00:37Z
labels:
  - bug
  - web
assignees:
  - keenan
---
While a run is queued or running, the run page polls
`/<repo>/runs/<id>/live` every few seconds. Every step start and finish changes
the logs version (`runLogsVersion`, `server/web/runs.go`), and the answer
replaces the whole `#run-logs` section with `hx-swap-oob="outerHTML"`.

That rebuilds every `<details>` in the section:

- An open step's log is thrown away and fetched again in a second request, so
  the pane collapses to its empty min-height and then grows back to its
  max-height: two layout shifts per transition, and a refetch of the step's
  whole byte range for every open row.
- The server picks the row to open on every draw, and `defaultStepLogURL`
  prefers the running step. As the run advances, the row a reader is reading
  closes and the next one opens by itself.
- If a reader closed the default row, the new markup still opens and loads it
  before `app.js` restores the recorded open state, so a closed step is briefly
  opened and downloaded again.

`app.js` already records the open state by id before a swap and restores it
after, which is why this looks like "the steps sometimes close" rather than
always: the boolean survives, the loaded output and the reader's place do not.

Expected: a live answer patches what changed and leaves the rest of the section
alone. The reader's open and closed steps, their loaded output, and their scroll
position last as long as the page does; the step to land on is chosen once, when
the page is drawn.

Acceptance criteria:

- A step that finishes, starts, or reports a new duration does not rebuild any
  step row.
- An open step keeps its loaded output across a status change; nothing refetches
  a range the page already has.
- The server does not move the open step after the page is drawn.
- A step that starts running gets its live pane without closing another step.
- A requeued run (a new attempt, a different log) still redraws the rows.
- A queued run draws the steps it is waiting for, so the run starting is a state
  change on rows the page already has.
