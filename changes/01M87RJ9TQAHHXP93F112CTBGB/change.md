---
title: "Report what a run was doing when an integration wait times out"
state: merged
author: keenan
base: main
head: 7178cad6da30afd446141ea1fa25849ff4a1e176
head_ref: run-timeout-message
closes:
  - 01M87RHPJTY5C2GXNPZRT1WNWP
created: 2026-11-24T21:49:36Z
merged_base: 51c4cc6696408cc65769a627f656ec78288299f6
merged_head: 7178cad6da30afd446141ea1fa25849ff4a1e176
merged_by: keenan
merged_at: 2026-11-24T22:02:00Z
---
Closes #373.

A verify run of #372's combined result failed
`TestRunArtifactsArePrivateForPrivateRepos` on a ten-second wait:

    no matching run after 10s; saw 1 run(s): [0xc026464e08]

That message is the problem this changes: a pointer list cannot distinguish a
run that is still queued from one that ran and failed from one whose runner
never reported — and the third is the one that happened here, or would have been
visible if the message had said so.

## What changed

- `waitForRun` names each run by id, status, attempt and lease deadline:

      no matching run after 10s; saw 1: 01M87RG... queued attempt 0
      no matching run after 10s; saw 1: 01M87RG... running attempt 1 leased until 2026-11-24T21:21:03Z

  A non-zero lease deadline says a report is still owed; an expired one with the
  run still running says the runner gave up sending it.

- `terminalRun` moved next to `waitForRun` and the three artifact tests use it
  instead of waiting for `StatusSuccess`. A job that ran and failed now fails the
  test with its exit code and log, rather than hiding behind a timeout.

## What this does not do

It does not fix a lost report. The evidence says the transient is not ours:

- the same tree passed its branch verify (`01M87NMZYYZPSPB6MZYT9YFSJSJA`
  equivalent — `01M87NMZYYZPSPB6MZYT9YFSJA`) and was merged;
- an earlier combined result on main, before this branch existed
  (`01M87MR0TTH1TG6GPA36MF391F`), failed **eight** tests with the same timeouts;
- `TestRunArtifactsArePrivateForPrivateRepos` passes 25/25 under deliberate
  contention (`-race`, four at a time, two cores), and the whole `server`
  package passes with `GOMAXPROCS=1 -parallel 2`;
- the lease sweep from #372 cannot orphan a result: `RequeueExpired` keeps the
  run's owner, and `RecordAttempt` accepts the late record from that owner while
  the run is queued (`TestRecordAttemptAcceptsALateFinishBeforeAnotherLease`).

So the honest position is that the runner's report was lost or refused for a
reason we cannot see in the log we have, and the next occurrence now prints the
status, the attempt and the lease — which is what a diagnosis needs. If it is a
lost report, the run will be requeued after the lease and the new message will
say `queued attempt 1` with no lease; if it is a failed job, it will say
`failed` and the log will be in the failure.

Verified with `go test ./server -count=1` and the run/store tests it touches.
