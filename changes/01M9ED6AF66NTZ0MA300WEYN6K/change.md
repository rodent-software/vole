---
title: "Patch a live run's step rows instead of rebuilding them"
state: merged
author: keenan
base: main
head: dbe485f709242ac99fced23907b894af9d69c2af
head_ref: stable-run-step-rows
closes:
  - 01M9ED58F45DFT3SFBYV1DSNBM
created: 2026-12-09T22:01:12Z
merged_base: b632be493aa46f0fa4f50ac3e26ae2b4c38fc1b5
merged_head: dbe485f709242ac99fced23907b894af9d69c2af
merged_by: keenan
merged_at: 2026-12-09T22:16:07Z
---
The run page polls while a job is queued or running, and every step start or
finish moved the logs version, which replaced the whole `#run-logs` section. Each
open step's output was dropped and fetched again, the pane collapsed to its empty
height and grew back, and the server's default-open step moved to the running step
so the row a reader was reading closed on its own. Fixes #474.

## What changed

- A live logs answer is now a patch: OOB swaps of each row's status and duration,
  the download link, the runner's setup note, and the pane of the step that just
  started running. None of these is a step row, so a row keeps its element, its
  open state, its loaded output, and its scroll position for the life of the page.
- `defaultStepLogURL` is chosen once, when the document is drawn. It is no longer
  part of `runLogsVersion`, so a run advancing cannot move the open step.
- The one case a patch cannot serve is a page whose rows came from a different
  attempt: a requeued run has another log and other ranges. The poll now names its
  attempt (`&attempt=`), and a mismatch replaces the section as before, with the
  recorded open state restored. A page too old to send an attempt is treated the
  same way.
- A queued run now draws the steps it is waiting for instead of "No log was
  archived for this run.", so the page starts with rows to patch and the reader
  sees the plan while waiting. `FullLogURL` now also requires an archived log, so
  the fallback pane cannot point at a log that does not exist.
- `app.js` follows the running pane across patches and drops its live marker as
  soon as the step's range is final, so a finished pane is never mistaken for the
  running one. The open-state record stays for the attempt-change replacement.

## Verification

- `gofmt -l .`, `CGO_ENABLED=0 go vet ./...`, `CGO_ENABLED=0 go test ./...`.
- `CGO_ENABLED=1 go test -race ./server/ ./server/web/`.
- `python3 scripts/check-deploy.py`, `python3 scripts/check-links.py`,
  `vole workflow check`.
- New tests: the live answer patches rather than rebuilds (`TestRunLiveFragmentSwapsOnlyMovedSections`),
  a queued run draws its steps (`TestQueuedRunShowsTheStepsItWaitsFor`), and the
  integration run covers a live poll patching the running row and an attempt
  mismatch replacing the section.
- `vole workflow run verify` did not complete on this machine: the copy into the
  guest failed with "No space left on device" (`paca: copy-in failed with status 2`).
  The individual checks above are what I could run; CI should be the authority on
  the rest.
