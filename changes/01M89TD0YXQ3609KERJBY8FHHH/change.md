---
title: "Sync zoom between the two sides of a model diff"
state: merged
author: keenan
base: main
head: 7d989146a0e792a4df512cdcb13b46f8c3918fde
head_ref: model-view-zoom-sync
closes:
  - 01M89T9XV03BVAXZ1FYZ7TRJNV
created: 2026-11-25T17:00:09Z
merged_base: f865b269cec588f02dc39892e053d19a463896d5
merged_head: 7d989146a0e792a4df512cdcb13b46f8c3918fde
merged_by: keenan
merged_at: 2026-11-25T17:44:34Z
---
A linked diff pair shared the model's turn but not the camera distance, so zooming one side with the wheel, a pinch, or the + and − buttons left the other side unchanged.

The pair now carries a shared distance as well as a turn. A controls change publishes the distance, a viewer that finishes loading adopts it, and reset and re-linking publish both halves. Framing a model during load or resize stays local so it cannot overwrite an existing shared view, and adopting a distance does not publish it straight back.

The docs now describe the turntable drag that landed earlier and say that Sync covers zoom.

`vole workflow check` and `vole workflow run verify` pass.
