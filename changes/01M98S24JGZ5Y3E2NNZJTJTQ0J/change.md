---
title: "Use the yellow-cheeked meadow mouse plate for the README header"
state: merged
author: keenan
base: main
head: c639e746b0b98cf675275e5e17db22750e1c6e78
head_ref: docs/xanthognathus-header
closes:
  - 01M98RYS8YT5WPAGWA9E4AK7WF
created: 2026-12-07T17:33:11Z
merged_base: 4df0a2dc619f41f80ce65e5a309abf7ee99a0d89
merged_head: c639e746b0b98cf675275e5e17db22750e1c6e78
merged_by: keenan
merged_at: 2026-12-07T17:35:21Z
---
Replace the Wilson's meadow mouse header with Audubon's yellow-cheeked meadow
mouse plate from the same series.

The Wilson's plate is cropped to 2.33:1, which cuts the painted vignette to a
band. The yellow-cheeked plate's painted area is 1.37:1, close to Paca's 1.4:1
header, so it can be exported at 1600×1143 and shown at the same height as
Paca's 1600×1142 header without losing the composition.

Source: J. W. Audubon, "Yellow-cheeked Meadow Mouse", Plate CXV of *The
Viviparous Quadrupeds of North America* (1847), lithographed and coloured by
J. T. Bowen. Public domain, Missouri Historical Society scan N08830 via DPLA.
The 5584×5113 archival capture is cropped to the painted scene; no plate
margin, title or colour-control strip is included.

Verified with `python3 scripts/check-links.py`, `vole workflow check`, and
`vole workflow run verify` (all jobs passed).
