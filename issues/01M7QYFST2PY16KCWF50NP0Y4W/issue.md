---
title: "The live step log tail replays a step's opening bytes"
state: closed
author: keenan
created: 2026-11-18T18:25:15Z
labels:
  - bug
  - ci
  - web
assignees:
  - keenan
---
While a job runs, its step log pane repeats the beginning of the step instead of continuing from where the last poll stopped.

The log endpoint reads `?after=N` as an absolute offset in the attempt log. For `?step=N` it clamps `N` up to the step's `LogOffset`. The live viewer in `app.js` starts its counter at `0` and adds the number of bytes it received, so after the first poll its counter is below the step's start offset; every early poll is clamped back to the step start and the opening bytes are appended again.

Two runs of the same job print an identical banner, environment line and step header, so the repeated prefix looks like output leaked from the other running job.

Acceptance:

- The live step viewer starts its byte counter at the running step's offset from the attempt log.
- Repeated polls continue where the previous response ended; no prefix is duplicated.
- A regression test pins the offset from the live step event through to the rendered page.

Scope: `server/web/runs.go`, `server/web/templates/run.html`, `server/web/static/app.js`, and the run-page template tests.
