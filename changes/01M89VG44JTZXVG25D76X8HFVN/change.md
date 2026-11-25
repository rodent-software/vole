---
title: "Give the model diff preview more height"
state: open
author: keenan
base: model-view-zoom-sync
head: 6c6949205afafd6c57a17b91f734d7085dbe9968
head_ref: model-view-diff-height
closes:
  - 01M89VCSW32KT1YVMGYDA4NQMM
created: 2026-11-25T17:19:19Z
---
A model diff drew each side in a fixed 320px box, which is much shorter than the wide panes a two-model diff occupies. The toolbar and orientation cube crowded the model.

The diff now follows the viewport like a full-width preview, capped at 520px because two panes may sit side by side, with a 320px minimum when the panes wrap.

This stacks on #380 because the deployed branch carries both. Retarget it to `main` once #380 lands.

`vole workflow check` and `vole workflow run verify` pass.
