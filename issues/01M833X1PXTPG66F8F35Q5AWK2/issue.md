---
title: "P2: Cancel a running job when a newer push supersedes its commit"
state: closed
author: keenan
created: 2026-11-23T02:31:30Z
labels:
  - availability
  - ci
  - p2
assignees:
  - keenan
---
## Why

A push that replaces a branch tip cancels the older commit's *queued* jobs but
leaves a *running* one alone. With long jobs and one runner slot, the new tip
then waits for a build that can no longer count.

Observed on the `rack` repository on 2026-11-23:

- 01:55Z: a push creates run `01M831T8RJR55RG4010E3EM1E4` (`check`,
  `seam-joint` @ `41d8b552`), step timeout 40m.
- 02:04Z: the single-slot runner leases it and starts `rack.py check`.
- 02:13Z: `seam-joint` moves to `9b6c62e`; `41d8b552` is no longer an object in
  the repository.
- 02:26Z: the stale run has 25 min of CPU in the OCC kernel and is still going;
  12 jobs are queued behind it, including the four jobs for `9b6c62e`.

The stale run was on track to burn the full 40 min step timeout.

## Current behaviour

`Store.CancelSuperseded` (`ci/runs/runs.go:892`) updates only queued rows:

```sql
... WHERE repo = ? AND ref = ? AND sha <> ? AND status = ? ...
```

The comment there and `TestCancelSupersededOnlyTouchesWaitingRunsOfTheSameRef`
(`ci/runs/runs_test.go:112`) make this deliberate: "canceling must not interrupt
a build". That is a defensible promise for a commit that will still be built
once; it is the wrong promise for a ref that has moved away from it.

The other half already exists. `CancelRunning` (`ci/runs/runs.go:828`) sets
`cancel_requested`, keeps the lease, and the runner stops at its next heartbeat;
`RecordAttempt` keeps the result canceled, and `RequeueExpired` cancels a
stop-requested run whose runner never comes back.

## Proposal

Extend `CancelSuperseded` to running rows of the same ref and trigger kind:

- set `cancel_requested = 1` for `status = running` and `sha <> keep`, leaving
  the lease in place so the runner can report its partial attempt;
- leave `cancel_actor` empty: nobody requested this, and the page already reads
  `cancel_requested` as "Stopped while running";
- leave queued handling unchanged.

The call site in `server/ci.go:256` already decides when a push supersedes
anything (push triggers, same ref, different SHA); this only changes what the
same decision does to a run that has started. The combined-result and event
paths stay untouched (`trigger_kind IN ('', 'push')`).

If interrupting work on a superseded tip is too strong as a default, make the
policy explicit (instance setting or per-workflow
`cancel-superseded: running|queued`), but the unconditional behaviour is the
better starting point: the push says the old tip is obsolete whether its run is
queued or running.

## Tests

- `ci/runs`: lease a run, call `CancelSuperseded` with a newer SHA, expect
  `cancel_requested = 1`, still `running`, lease kept; a `RecordAttempt` then
  stores canceled. A run at `keep`, a queued run, and another ref keep today's
  expectations.
- `server`: a push while a job runs marks it stopping, the runner's next
  heartbeat stops the container, and the new tip's job gets the slot.
- `RequeueExpired`: a stop-requested running run whose runner vanished becomes
  canceled.

## Related

A separate queue-cost issue from the same report: `opened` and `updated`
change-request events each queue a full job set for the same SHA and do not
supersede each other. Eight of those twelve queued jobs were `main@25b6a4e`,
which had already passed as a push.
