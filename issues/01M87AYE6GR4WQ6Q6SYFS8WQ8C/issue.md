---
title: "Live run status stops while the window is unfocused and the timer keeps counting"
state: closed
author: keenan
created: 2026-11-24T17:51:34Z
labels:
  - bug
  - web
assignees:
  - keenan
---
A repository page left open in an unfocused window keeps its durations moving
while its status stops changing. The clock is client-side arithmetic from a
start timestamp (`server/web/static/app.js`), so it jumps to the right value the
moment the reader comes back. The status is server-rendered HTML and only moves
when something re-fetches it. That makes a page that is minutes behind look
current.

## What is wrong today

- The run page refreshes itself only while the run was already running when the
  page loaded (`Live: run.Status == runs.StatusRunning`), so a queued run's page
  never picks up the start or the finish.
- The overview's recent runs and the runs tab have no refresh at all.
- The change request sidebar polls every 20s and the header counts every 30s,
  but app.js skips those polls while the tab is hidden and does not catch up on
  focus.

A hidden tab cannot be watched, so the answer is not to poll in the background.
The reader should see the truth as soon as the window is focused again: refresh
on focus, and until that refresh lands, say that the answer is old.

## Acceptance criteria

- A queued or running status (the only kinds whose word can change) is marked
  stale while the window is unfocused, with one quiet line naming when the page
  was last checked. A finished status is never marked, because it cannot change.
- Refocusing refreshes immediately rather than at the next poll interval. A
  refresh that fails leaves the stale mark in place.
- The overview's recent runs and the runs tab refresh like the pages that
  already poll.
- A run row shows one timer, not a queue time and a run time side by side:
  queued shows the queue wait, running the run time, and finished the total.
- The status dot of a running job pulses while the page is live, and stops
  pulsing (and goes hollow) while the status is stale.
