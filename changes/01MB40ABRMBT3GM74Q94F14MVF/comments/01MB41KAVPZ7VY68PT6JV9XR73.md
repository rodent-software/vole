---
author: rodent-coder
created: 2026-12-30T17:57:35Z
reply_to: ""
kind: finding
severity: non-blocking
head: e32c24e97111f2978cf1098ba2fa65ee671082bd
path: server/web/templates/run.html
side: new
line: 98
blob: 0abd6a76b3c6ebf6002f55ee03fe404843d0d8f8
---
Automated review for head `e32c24e97111` (Non-blocking).

These provenance `<details>` live inside `#run-live-body`, which is replaced with `hx-swap="outerHTML"` whenever the live version changes for a queued or running run (line 21). `app.js` only records and restores the open state of `details.run-log[id]`, and neither `.run-detail-section` has a stable `id`, so an expanded Source or Execution section collapses on the next live swap (step transition, status change, cancel, finish). If a reader opens provenance while the run is active, they lose their place. Consider giving the two sections stable ids and restoring their open state alongside the step accordions in the existing `htmx:beforeSwap`/`htmx:afterSettle` handler, or otherwise preserving them across the live swap.
