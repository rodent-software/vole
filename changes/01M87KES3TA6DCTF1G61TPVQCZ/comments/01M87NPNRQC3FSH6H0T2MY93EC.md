---
author: keenan
created: 2026-11-24T20:59:34Z
reply_to: ""
---
Measured on this instance's runner, which is much slower than a local
sixteen-core machine (and is the reason the description's container figures were
optimistic):

| | before (32eefb5) | after (484548c) |
|---|---|---|
| test step | 10m 45s | **9m 1s** |
| whole job | 12m 36s | **11m 35s** |
| `server` package elapsed | 551 s | **414 s** |
| sum of all package elapsed | 978 s | **829 s** |

So on this runner the change is worth about 13% of the job, not the 2.3x the
local accumulated figure suggests: the runner has roughly 1.5 cores of effective
throughput, and the remaining time is per-test git, ssh and CLI subprocess work
rather than schema creation.

I tried to buy more with parallelism (`go test -parallel 16`, since these tests
mostly wait on child processes). It failed on this runner: with sixteen tests in
flight each test's own wall clock grew past the timeouts the suite is written
with — runs did not reach "queued" within ten seconds, and the `server` package
spent 601 s and failed. It is reverted in a33f2d0, whose tree is identical to
the green 484548c; the revert commit explains why. Raising the timeouts to make
oversubscription pass would hide the contention that caused the failures, so I
did not.

What would actually help this runner next, in order: fewer `vole` CLI round
trips in tests (each write is an SSH `whoami`, a commit and a metadata push
through two hook processes — a product change, not a test one), the same
per-test schema cost in `forge/index` and `server/hook` (about 10 s and 8 s of
their sums), or a runner with more CPU.
