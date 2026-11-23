---
title: "P2: A newer event for the same change, issue, or comment queues another full job set"
state: closed
author: keenan
created: 2026-11-23T02:35:53Z
labels:
  - availability
  - ci
  - p2
assignees:
  - keenan
---
## Why

Every metadata edit of a change request fires a `change-request` event on its
base branch. Each event queues a full set of jobs for every workflow that
listens, with a fresh occurrence, and nothing supersedes the previous event's
queued set. An event run is a new occurrence by design, and `CancelSuperseded`
only runs for pushes.

Observed on the `rack` repository on 2026-11-23: `main@25b6a4e` had two full
sets of the four Verify jobs queued, one from `opened change` at 01:55Z and one
from `updated change` at 02:13Z, on a runner with `--jobs 1`. The same commit
had already passed those jobs as a push at 00:36Z. The newer event then waits
behind the older event's identical work, and the queue grows with every edit.

## Current behaviour

`server/events.go` queues each action with an occurrence of
`<metadata-sha>:<trigger>:<action>:<subject>` and calls `queue` with
`cancelSuperseded: false`. `queue` only retires older work when that flag is set,
which happens for pushes (`server/ci.go`). The unique key includes the
occurrence, so two events for the same subject never dedupe.

Leaving a running event handler alone is right: it is already acting on the
event it received. The problem is the queued ones, which have not started.

## Proposal

Give a run the subject of the event that queued it: the change-request ID, the
issue ID, or, for a comment, `<entity-id>:<comment-id>` so different comments
stay independent. Then, before queueing an event batch, cancel queued event runs
for the same repository, trigger, and subject whose occurrence is not part of
this batch:

- queued rows only; a running handler finishes;
- only if the new event owes at least one run, so an event that matches no
  workflow does not destroy the previous event's work;
- schedules and manual dispatches keep their own occurrences and are not
  superseded.

The batch is the set of occurrences produced by one metadata change, so an
`edited` and an `assigned` action from the same push do not cancel each other.
The store query needs no ref because the subject is a globally unique entity ID;
a base branch that moved should not keep the old queued set alive.

## Tests

- `ci/runs`: queue three occurrences for one subject and one for another; cancel
  with the newest batch's occurrences kept, and expect only the older queued
  runs of that subject to be canceled. A running run of the subject is left
  alone, and another subject or trigger is untouched.
- `server`: opening then updating a change leaves one queued set for the
  workflow's jobs; a second change's set survives; a running handler is not
  stopped.
