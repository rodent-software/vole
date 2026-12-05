---
title: "Poll a live run page's version instead of reloading it every two seconds"
state: merged
author: keenan
base: main
head: cf02122853a3b1399939b6664ae6c35967fbdbb5
head_ref: live-run-version-poll
closes:
  - 01M93GGTGY46TY1JFYWJ4KDWZG
created: 2026-12-05T16:28:26Z
merged_base: fa74a1327279b918d365876b2a9397c651fa9e32
merged_head: 6d811c8dc2250e24aa882d55dca2402d6c8089fe
merged_by: keenan
merged_at: 2026-12-05T16:45:49Z
---
Fixes #436.

A live run page reloaded itself every two seconds whenever no step was running:
a queued run waiting for a runner, a run preparing its image, and the gap
between two steps. The page now polls a small version of the run and reloads
only when that version moved.

Implementation:

- `RunLive` (`GET /<name>/runs/<id>/live`) answers with `runLiveVersion`, a hash
  of the state a reload would draw: status, attempts, stop request, environment,
  step rows, and the log bar's attempt numbers. It leaves out durations and log
  sizes, which move continuously and are not worth a reload; the page's clocks
  already tick from rendered timestamps.
- `RunPage` embeds that version and the endpoint URL on the live summary, and
  `liveRunState` factors out the record/live-step loading the two handlers share.
- `app.js` replaces the two-second `location.reload()` with a two-second poll of
  that endpoint. Same version: the page stays put and the stale mark clears;
  different version: one reload, which is how the next step opens and the
  finished run appears. Unfocused windows still skip requests, and a refocus
  still checks immediately. The poll is a single timer chain, so focus events
  cannot stack into several loops.

Verification:

- `vole workflow run verify` passes locally, including the race test suite, the
  generated CLI reference, the docs build, licenses, and govulncheck. The
  branch's own run on the instance is queued for a runner.
- `go test ./...` includes the streaming integration test, now asserting a
  queued page's rendered version equals the endpoint's answer.
- Exercised the real `app.js` in headless Chromium and Firefox against a stub
  endpoint: no navigation over seven seconds of an unchanged run, then exactly
  one reload after the version changed.
