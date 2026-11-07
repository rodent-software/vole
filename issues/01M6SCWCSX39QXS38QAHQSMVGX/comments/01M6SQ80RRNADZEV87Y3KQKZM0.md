---
author: keenan
created: 2026-11-07T00:41:27Z
reply_to: ""
---
The last must-fix item is up as #220 (`runner-stop-drains`): a signal now drains.

- `SIGTERM`/`SIGINT` stops leasing, prints one line, and lets the jobs in flight
  finish and report; a second signal ends the process at once.
- The parked lease was the awkward part: that read belongs to the session's decoder,
  so the only way to cut it short is to end the connection. A slot parked on a lease
  holds no job, so hanging up costs nothing.

One thing to know: the packaged unit kills the process 60 seconds after SIGTERM
(`TimeoutStopSec`), so longer builds are still lost. `docs/runner.md` and
`docs/deploy/runner.md` show the drop-in to raise it; I did not change the unit's
default, because "wait forever on stop" is a machine-by-machine decision.

That is every item on the must-fix list: locks + trim timer (#217), `--jobs` (#218),
one build per digest (#219), and drain (#220).

What is left before closing this is observation, not code:

1. `--jobs 4` running four real jobs on a machine with a container runtime, with the
   runners page showing four sessions and what each is building.
2. `--jobs 2 --once` leasing at most two jobs and exiting.

Both are implemented and the halves are tested separately; the end-to-end run is the
one thing a unit test cannot do. If you want, I can do the second by driving the
verify workflow against a scratch instance.
