---
title: "A live run page reloads itself every two seconds while no step is running"
state: closed
author: keenan
created: 2026-12-05T16:27:43Z
labels:
  - bug
  - web
assignees:
  - keenan
---
The run page keeps itself current while a run is queued or running by reloading
the whole page every two seconds whenever there is no running step to tail.
That is not only the gap between two steps: it is also a run waiting for a
runner and a run still preparing its image or container, which can last minutes.
The page flashes, loses scroll position, and refetches its log panes for as long
as the wait lasts; it reads as the browser being stuck in a refresh loop.

The page already carries a live region, and the server knows exactly which part
of a run can move while it is live. Give the page a small version of that state
-- status, attempts, stop request, environment, step rows, and the attempt
numbers in the log bar -- and let it poll the version. Reload only when the
version moved, which is when a reload would actually draw something different.
The page's clocks already tick from the timestamps rendered into it, so elapsed
time must not count as a change.

Acceptance:

- A queued page, and a running page between steps, polls a small version and
  does not reload while nothing changes.
- A step starting, the run ending, a stop request, or the runner reporting its
  environment still updates the page promptly.
- The running step's tail keeps its current behaviour, and a step boundary still
  opens the new step.
- Tests cover the version moving for run state and staying put for elapsed time,
  and a queued page's rendered version matching the endpoint's answer.
