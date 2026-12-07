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

The full 1.37:1 vignette at 1600×1143 left a band of empty sky above the hills
and foreground below the voles. A centered 2:1 crop at 1600×800 keeps all three
voles, the rock and the mountains, and cuts only the tips of the tallest grass
and the empty foreground. It is close to the previous 1600×687 banner height,
so the front page does not grow much taller.

The plate has no more width to give: its painted area is 1.37:1, and a 2.33:1
banner would cut more of the tall grass. The paper margins beside the vignette
are empty cream, so including them only adds dead space.

Source: J. W. Audubon, "Yellow-cheeked Meadow Mouse", Plate CXV of *The
Viviparous Quadrupeds of North America* (1847), lithographed and coloured by
J. T. Bowen. Public domain, Missouri Historical Society scan N08830 via DPLA.
The 5584×5113 archival capture is cropped to the painted scene; no plate
margin, title or colour-control strip is included.

Verified with `python3 scripts/check-links.py`, `vole workflow check`, and
`vole workflow run verify` (all jobs passed).
