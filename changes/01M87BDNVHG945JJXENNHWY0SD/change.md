---
title: "Refresh run status on focus, and show one clock per job"
state: merged
author: keenan
base: main
head: 4489805d9d86920f41469f281c91a19acb904e58
head_ref: live-run-status
closes:
  - 01M87AYE6GR4WQ6Q6SYFS8WQ8C
created: 2026-11-24T17:59:53Z
merged_base: 8ca8bbe04848a350f514eb956f70951b701bcd9c
merged_head: 4489805d9d86920f41469f281c91a19acb904e58
merged_by: keenan
merged_at: 2026-11-24T18:14:48Z
---
The runs UI showed a duration that kept moving beside a status that had stopped
changing. The clock is client-side arithmetic from a start timestamp; the status
is server-rendered HTML. This makes the status correct as soon as the reader
returns, instead of polling for a page nobody is reading.

## Implementation

- app.js treats `[data-live]` as a live region. A poll that comes due while
  `document.hasFocus()` is false is skipped and the region is marked stale.
  Returning to the window dispatches `vole-refresh`, which every live element
  answers immediately; only a successful response clears the mark.
- The repository header shows `updates paused · last checked X ago`, computed
  from the oldest stale region. Queued and running dots go hollow and stop
  pulsing while stale, and `running now` drops the `now`. Finished statuses are
  never marked, because they cannot change.
- New fragments: `/{name}/overview/runs` and `/{name}/runs/live`. Both render
  rows only, so the page shell, the reader's place, and any open form survive a
  poll. The filter and page travel with the runs poll.
- The run page's own loop pauses with the window and refreshes on focus. It now
  runs for a queued run as well as a running one, so a queued page picks up the
  start it was waiting for.
- `run_times` renders one clock: the queue wait while queued, the run time while
  running, and the total it took once finished. The runs table has one Time
  column instead of separate Duration and Queued columns. The run page keeps its
  duration and queue-wait cards, which is the page for both numbers.
- `.status.running::before` pulses while live; reduced motion turns it off.

## Verification

- `vole workflow check`
- `vole workflow run verify` — all steps passed, including the race suite, the
  docs build, and the generated CLI reference.
- New tests: `TestRunListsRefreshInPlace` covers both fragments, the one-clock
  row, and the filter on the poll; `TestRunTimesShowOneClock` pins one clock per
  phase; the run-page and request/counts poll tests cover the live attributes
  and the `vole-refresh` trigger.

Fixes #367.
