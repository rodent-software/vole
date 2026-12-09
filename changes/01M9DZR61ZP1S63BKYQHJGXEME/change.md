---
title: "Update a live run in place instead of reloading the page"
state: merged
author: keenan
base: main
head: f0af7ebe32c33381e9d68a84d31d74d075ae4af7
head_ref: live-runs-in-place
closes:
  - 01M9DZ8Z79RF7B23D3JB4GMPP8
created: 2026-12-09T18:06:17Z
merged_base: aa0670dc9aa5eb253c5d5cccb8e71293efc13b86
merged_head: f0af7ebe32c33381e9d68a84d31d74d075ae4af7
merged_by: keenan
merged_at: 2026-12-09T18:17:24Z
---
The run page's live poll fetched a version hash and called `location.reload()`
when it moved. Starting, reporting an environment, requesting a stop, or
finishing all redrew the document, refetched open logs, and lost the reader's
place. The runs list already used an htmx fragment; this does the same for the
run page.

The head, status, actions, and summary cards are now one htmx fragment. The
logs have their own version: a status-only change leaves an open step alone,
while a step row or the attempt moves replaces the logs and artifacts out of
band. Open steps are recorded by id before a swap and reopened after settle,
and the running step's tail reattaches to the new pane. A step whose range is
final asks for the live refresh instead of reloading the document. The old
version endpoint remains for the no-script path and the queued-page integration
test; a fragment request with current versions answers 204.

The background-tab failure was in the focus gate. Polling pauses while the
window is unfocused, and the return refresh required the same focus check, so a
tab that became visible before (or without) a focus event dropped the refresh.
A return now opens a short window for the polls and the step tail, then the
pause resumes. Opening a log step no longer sets the `detached` flag that
stopped version checks entirely.

Verification: `gofmt`, `go vet ./...`, `go test ./...`, `-race` on the server
and web packages, `node --check` on `app.js`, and `vole workflow check` pass.
The integration test covers the queued page's htmx answer: 204 when the
versions are current, the head-and-summary fragment when stale, logs untouched
for a summary-only change.
