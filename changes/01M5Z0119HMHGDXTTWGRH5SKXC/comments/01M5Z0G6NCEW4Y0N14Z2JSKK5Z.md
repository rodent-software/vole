---
author: keenan
created: 2026-10-27T15:43:42Z
reply_to: ""
---
Added a second commit to this branch: the burst was working but looked wrong — 120
particles at `scalar: 1` from one point read as a small puff on a full-width page.

It is now two of the library's own examples:

- the **realistic look** preset for the opening burst (`particleCount: 500`,
  `spread: 180`, `ticks: 400`, `gravity: 0.5`, `decay: 0.92`,
  `startVelocity: 30`, `scalar: 1.2`);
- the **fireworks** volley from both edges, tapering over 1.2s instead of the
  example's 15, so the page you land on is not raining confetti for a quarter of
  a minute.

Measured in a headless Firefox at 1360x682 after a real Merge click: 181 frames
over 3s, median 17ms, p95 20ms, worst 23ms — 60fps — and the canvas is gone 6s
later, because the volley's timer ends with the burst instead of lingering.

Both settings honour `prefers-reduced-motion` through `disableForReducedMotion`,
and the CSP is still untouched.
