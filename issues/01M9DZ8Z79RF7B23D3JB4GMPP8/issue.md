---
title: "A live run page reloads itself and comes back stale after a background tab"
state: closed
author: keenan
created: 2026-12-09T17:57:59Z
labels:
  - bug
  - web
---
The run page's live state is updated by reloading the whole document. Its
`/runs/<id>/live` endpoint returns a version hash; when the hash moves, `app.js`
calls `location.reload()`. A queued run starting, a runner reporting its
environment, a stop request, or a run finishing all redraw the page, refetch
every open log, and lose the reader's place. The runs list already answers its
poll with the list fragment and swaps it with htmx; the run page should update
the status and summary the same way.

Two related failures make it worse:

- Opening any log step sets `detached = true`. From then on the version poll
  returns without checking at all, and a running step's final tail skips the
  reload. The page then stays on "running" until the reader refreshes manually,
  even after the run has finished.
- The refresh path requires `document.hasFocus()`. A tab returning from the
  background can become visible before the window focus event, or without one
  on some platforms, so `vole-refresh` is never dispatched. The htmx
  `htmx:beforeRequest` guard also drops a poll when focus is momentarily false,
  which leaves the stale mark with nothing to clear it.

## What to do

- Poll a small run fragment with htmx instead of a hash plus `location.reload()`.
  Swap the page head (status, attempt, actions) and the summary cards in place.
  Keep the open log steps: the reader's open/closed state survives the swap.
- Only replace the logs section when its own version moves (a step starts or
  ends, the attempt changes, the log bar changes). A status-only change must not
  refetch logs. Replace artifacts in the same response, out of band.
- Reuse the live tail: after a logs swap, start tailing the new running step
  and stop the old loop. A finished step asks for an immediate live refresh
  instead of reloading the document.
- Pause live polling when the tab is hidden, not merely unfocused, and refresh
  as soon as it is visible. Drop the focus requirement that can swallow the
  return; keep the stale mark until a poll succeeds.
- Remove the `detached` freeze. A reader opening a step should not stop the
  status from updating.

## Acceptance

- A queued→running, running→finished, cancel request, or environment report
  updates the page head and summary without a document reload; no open log is
  refetched for a status-only change.
- A step boundary updates the logs in place, preserves open steps, and opens
  the new running step's tail. The document does not reload.
- A tab hidden while the run changes refreshes on return; the stale mark clears
  only after the refresh succeeds.
- A reader who opens a log step still sees the status and summary move.
- The `/live` endpoint still answers the version for the existing queued-page
  integration test, and a fragment request for a current version answers 204.
