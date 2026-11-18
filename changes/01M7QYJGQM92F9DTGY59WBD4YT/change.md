---
title: "Start the live step tail at the step's offset"
state: open
author: keenan
base: main
head: f32f846db159c21ba24c4e5c3005ba4da87aceb4
head_ref: fix/live-step-log-tail
closes:
  - 01M7QYFST2PY16KCWF50NP0Y4W
created: 2026-11-18T18:26:44Z
---
The log endpoint reads `?after=N` as an absolute offset in the attempt log, and clamps it up to the step's start when `?step=N` narrows the response. The live viewer started its counter at zero and then added the bytes it received, so its counter stayed below the step's start: every early poll was clamped back to the step start and replayed the step's opening bytes.

Two runs of the same job print an identical banner, environment line and step header, so the repeated prefix looked like output leaked from the other running job. The queue and log documents are keyed by run id and were not mixing anything.

The page now carries the step's `LogOffset` (from the live step event) and the viewer starts its tail counter there, matching the endpoint's contract. The template test pins the rendered attribute and a `runSteps` test pins the value coming from the event.

Verified with `./vole workflow check` and `./vole workflow run verify` (all jobs passed).
