---
author: keenan
created: 2026-11-06T22:17:13Z
reply_to: ""
---
Slice 2 is up as #218 (`runner-jobs`): `vole runner --jobs N`.

- N slots in one process, one session each; the server side needed no change.
- Process work (directories, cache bounds, leftover sweep, connections, `--repos`
  check) happens once, before any slot starts.
- A refused job stops every slot; a lost connection reconnects that slot with a
  doubling delay and the job is requeued when its lease expires. `--once` keeps the
  one-shot shape.
- The log stream moved from the session to the job, which is what made two jobs on
  one session impossible to confuse.
- `RUNNER_JOBS` in the first-boot renderer, plus `docs/runner.md`,
  `docs/cli.md`, `docs/deploy/runner.md` and `packaging/runner.env`.

`vole workflow run verify` passes, including `go test -race ./...`. New tests: four
sessions lease four distinct runs, `max_jobs_per_repo` caps a burst across sessions,
and the refusal/reconnect split.

Left for slice 3: the image-build singleflight. I also left SIGTERM draining out of
this change — it needs `signal.NotifyContext` plus a way to cut a parked lease short,
and a second signal still has to kill the process. With `--jobs` that is N jobs lost
instead of one, so I would take it before calling this feature done; say if you want
it in slice 3 or on its own.
