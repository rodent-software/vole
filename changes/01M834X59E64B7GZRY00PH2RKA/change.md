---
title: "Retire the queued runs of an event a newer one replaced"
state: merged
author: keenan
base: main
head: 8ca8bbe04848a350f514eb956f70951b701bcd9c
head_ref: 01M83452NP0M6GYM8N4WM2ZAD2-supersede-event-runs
closes:
  - 01M83452NP0M6GYM8N4WM2ZAD2
created: 2026-11-23T02:49:03Z
merged_base: 3031e35772b7d5498c3cb1427424169889632ab5
merged_head: 8ca8bbe04848a350f514eb956f70951b701bcd9c
merged_by: keenan
merged_at: 2026-11-23T02:53:29Z
---
Opening a change request and then editing it queued two full sets of the same jobs on the same base commit. Neither superseded the other: an event run is identified by its occurrence, which is what lets a later edit run the same commit again, and `CancelSuperseded` only runs for pushes. On a runner with one slot the newer event then waited behind the older event's identical work, and every further edit added another set.

A run now records the subject of the event that queued it: the change-request ID, the issue ID, or `<entity>:<comment>` for a comment, so different comments stay independent. When an event's batch is queued, `CancelSupersededEvents` cancels the queued runs of an older event for the same repository, trigger, and subject, keeping the batch's own occurrences so the actions of one event do not cancel each other. Only queued rows are touched: a handler that has started finishes, because it is already acting on the event it received. Schedules and manual dispatches have no subject and keep their current behavior, and an event that owes no run does not retire the previous event's work.

The lookup needs no ref: the subject is a globally unique entity id, so a base branch that moved does not keep the old queued set alive, and another change request's queue on the same branch is untouched. The run row carries the subject in a new column, added by the existing migration path, with an index for the cancel query.

Verified with `go test ./server/`, the store tests, and `vole workflow run verify`.

Closes #364.
