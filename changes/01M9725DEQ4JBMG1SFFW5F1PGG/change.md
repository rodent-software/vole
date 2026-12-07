---
title: "Use the Paca warm pool and re-land the Paca executor lifecycle work"
state: open
author: keenan
base: main
head: 8a34ade59a5e835413f76801836c3fb23ce0812d
head_ref: feat/paca-warm-pool
created: 2026-12-07T01:33:47Z
---
This branch re-lands the Paca executor work that was closed as a stack and adds
the warm-pool checkout.

- Network modes, VM CPU/memory limits, secrets-file validation and capability
  reporting were already implemented but never reached main.
- `Prepare` pulls/prepares a local Paca image, image-file definitions build a
  VM snapshot, and the job tree is copied in/out with `paca cp` instead of the
  virtiofs share.
- `Prune` calls `paca image prune --images --age` and `Reconcile`/cleanup use
  `paca rm --force`.
- `Start` now passes `--pool` (and `--pool-target`, default 2) so a macOS job
  adopts an idle pre-booted guest. `PACA_POOL=0` disables it and
  `PACA_POOL_TARGET` changes the target. A missing or incompatible slot falls
  back to a cold boot inside `paca create`.

The Paca side is in paca #75. With a filled two-slot pool, Paca measured
claim + first exec at 273 ms p95 for one job and 185 ms for two concurrent
checkouts on the pinned Mac.
