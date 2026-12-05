---
title: "Paca executor: image-file recipes as VM snapshots"
state: closed
author: keenan
base: feat/paca-image-pull
head: 69acde977739f2df78f29de90cfaf3f5f32ee0e0
head_ref: feat/paca-image-file
created: 2026-12-05T17:01:07Z
---
Phase 3 of the Tart-parity plan: `image-file:` now has a macOS meaning instead
of being refused.

- `Prepare` parses the same `from`/`env`/`run` definition a container job uses.
- It prepares the base image, boots a temporary Paca guest, runs each recipe
  command as root with the recipe environment, syncs, and calls `paca image
  commit` to snapshot the guest into a prepared image.
- The image is named by the definition digest, so the recipe is built once and
  reused for later jobs.
- The temporary build run is removed on success and on every error path.
- Help, `docs/runner.md`, `docs/workflows.md` and `docs/cli.md` describe the VM
  recipe.

The fake-CLI test covers the create/exec/commit sequence and the stable image
name. The Paca half is Paca #44.

This is stacked on #439 (phase 2) and should land after it.

Refs 01M92FQ9DWT0P1SDR6DS6RCKNB.
