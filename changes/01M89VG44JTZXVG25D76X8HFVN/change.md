---
title: "Give the model diff preview more height"
state: merged
author: keenan
base: main
head: 6c6949205afafd6c57a17b91f734d7085dbe9968
head_ref: model-view-diff-height
closes:
  - 01M89VCSW32KT1YVMGYDA4NQMM
created: 2026-11-25T17:19:19Z
merged_base: 7d989146a0e792a4df512cdcb13b46f8c3918fde
merged_head: 6c6949205afafd6c57a17b91f734d7085dbe9968
merged_by: keenan
merged_at: 2026-11-25T17:44:47Z
---
A model diff drew each side in a fixed 320px box, which is much shorter than the wide panes a two-model diff occupies. The toolbar and orientation cube crowded the model.

The diff now follows the viewport like a full-width preview, capped at 520px because two panes may sit side by side, with a 320px minimum when the panes wrap.

This stacks on #380 because the deployed branch carries both. Retarget it to `main` once #380 lands.

`vole workflow check` and `vole workflow run verify` pass.
