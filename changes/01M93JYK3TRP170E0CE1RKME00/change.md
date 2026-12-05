---
title: "Paca executor: force cleanup of wedged runs"
state: closed
author: keenan
base: feat/paca-prune
head: 0a3e89e206f69e9a31ab9d68892b56e483be48fb
head_ref: feat/paca-cancel-cleanup
created: 2026-12-05T17:10:11Z
---
Phase 8 of the Tart-parity plan: a Paca guest that is wedged in boot must not
leave a VM host behind after cleanup.

- `Executor.remove` invokes `paca rm --force`, so cleanup kills the host process
  if the normal stop path does not finish.
- The fake-CLI test asserts the force flag on the reconcile/cleanup path.

The Paca half is Paca #49. This is stacked on #442 (prune) and should land
after it.

Refs 01M92FQ9DWT0P1SDR6DS6RCKNB.
