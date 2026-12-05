---
title: "Paca executor: prune pulled images by age"
state: closed
author: keenan
base: feat/paca-copy-in
head: 0e2f59586708af4d30787e7d74df7f9935776aac
head_ref: feat/paca-prune
created: 2026-12-05T17:05:50Z
---
Phase 7 of the Tart-parity plan: Paca now bounds its own image storage instead
of returning a no-op from `Prune`.

- `Executor.Prune` calls `paca image prune --images --age <seconds>` and parses
  the `reclaimed <bytes>` line. Zero age remains a no-op, matching the runner's
  policy.
- The Paca command only reclaims pulled images with a source and unreferenced
  blobs; prepared local bases and image-file builds are kept, so a prune cannot
  delete the image the runner depends on.
- The fake-CLI test asserts the prune arguments, the returned byte count and
  the zero-age no-op.

The Paca half is Paca #48. This is stacked on #441 (copy-in) and should land
after it.

Refs 01M92FQ9DWT0P1SDR6DS6RCKNB.
