---
title: "Stop a superseded build instead of leaving it to finish"
state: merged
author: keenan
base: main
head: 3031e35772b7d5498c3cb1427424169889632ab5
head_ref: 01M833X1PXTPG66F8F35Q5AWK2-cancel-superseded-running
closes:
  - 01M833X1PXTPG66F8F35Q5AWK2
created: 2026-11-23T02:44:38Z
merged_base: 3ae0f57910a477f9fddcb2ccd282719e67a3eab6
merged_head: 3031e35772b7d5498c3cb1427424169889632ab5
merged_by: keenan
merged_at: 2026-11-23T02:50:08Z
---
A push replaced a branch tip, canceled the older commit's queued jobs, and left a running one alone. On a single-slot runner that means the runner keeps building a commit the branch no longer names while the new tip waits, and a rewrite can leave the commit unreachable: on `rack`'s `seam-joint` branch the replaced tip ran for 27m38s with 12 jobs queued behind it.

`CancelSuperseded` now covers running rows as well: it sets `cancel_requested` and leaves the lease, which is the same path a manual cancel takes. The runner learns on its next heartbeat, stops the container, and reports a partial attempt; `RecordAttempt` keeps it canceled rather than failed, and `RequeueExpired` still turns a requested stop whose runner vanished into canceled instead of making it leasable again. Queued handling is unchanged, and the filter remains push runs only: an event run is a new occurrence, not a replacement.

The stale-deploy test used a second push to move the tip under a running build. Since a push now stops that build, the test moves the tip with a fetch instead, which is the window the deploy guard exists for, then pushes a third commit to keep the fresh-build half of the test. A new reconcile test checks that the replaced tip's running run is asked to stop.

Verified with `go test ./server/`, the store and ssh packages, and `vole workflow run verify`.

Closes #363.
