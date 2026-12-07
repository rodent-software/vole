---
title: "Fit the README header to the shared template"
state: closed
author: keenan
base: main
head: 29845385ebe9f7155246cab310a34d3d5981db32
head_ref: docs/tighter-header
created: 2026-12-07T04:25:01Z
---
The header becomes a 1600x914 transparent canvas with the illustration scaled to fit and centred, the same canvas Paca is adopting in its request #94.

The crop is trimmed from the full 2.33:1 vignette to 1.75:1: only the side margins go, keeping the sky above the treeline, the farmhouse, the fence line, both voles, their tails and the foreground grass. Anything tighter starts clipping the right vole's tail.

That 1.75:1 crop is then placed on the canvas at 1522x870, leaving the same 22 px margin the paca header has, so both READMEs render the image at the same height regardless of the column width. The background outside the illustration is transparent: no mat, no fill, no added rules.

WebP with alpha, about 274 KiB. The README and its credit line are unchanged.
