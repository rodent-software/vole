---
title: "Rebuilding an instance per test is most of the CI time, and the queue waits on timers"
state: closed
author: keenan
created: 2026-11-24T20:19:45Z
labels:
  - testing
assignees:
  - keenan
---
The verify job is dominated by `go test -race ./...`, and most of that is the
`server` package. Measured on a 16-core machine (`go test -json`, summing the
per-test elapsed times, so parallelism does not hide it):

- 332 tests, **650 s** of accumulated test time, giving ~48 s of wall time at
  sixteen parallel tests.
- 253 of them build a whole instance from an empty directory. That costs
  ~550 ms per fixture (~750 ms under `-race`), and ~425 ms of it is `forge.Open`
  creating schemas: `index.Open` on an empty file is 226 ms and `runs.Open`
  152 ms, almost all of it DDL through `modernc.org/sqlite`. Opening the same
  files again is 3 ms and 17 ms.
- Queue tests wait on timers rather than events: the push spool was read once a
  second, the lease janitor swept every five seconds whatever the lease was,
  `waitForRun` polled at 100 ms, and a merge-when-ready request waited for the
  five-second landing sweep even after the result it was waiting for had been
  stored.

The same timers are user-visible latency in production: a push waits up to a
second to queue its first job, a dead runner's job waits up to five seconds past
its lease, and an armed landing waits up to five seconds after its combined
result turns green.

Acceptance: the fixture is a copy of a prepared instance rather than a rebuild;
the push spool is consumed within a quarter second and once at startup; the lease
sweep follows the lease; an armed landing looks when it is armed and when a run
finishes. The `server` package's accumulated test time should halve, and
`vole workflow run verify` must still pass.
