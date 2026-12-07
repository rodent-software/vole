---
title: "Tighten the README header to a 2:1 crop"
state: open
author: keenan
base: main
head: c5ee4f5b7f61befcebdca3166f2f808ec58aaaca
head_ref: docs/xanthognathus-header
closes:
  - 01M98RYS8YT5WPAGWA9E4AK7WF
created: 2026-12-07T17:39:10Z
---
#450 landed the swap with the full 1.37:1 vignette at 1600×1143. That leaves a
band of empty sky above the hills and foreground below the voles.

Center a 2:1 crop at 1600×800 instead: it keeps all three voles, the rock and
the mountains, and cuts only the tips of the tallest grass and the empty
foreground. It is close to the previous 1600×687 banner height, so the front
page does not grow much taller.

The plate has no more width to give. Its painted area is 1.37:1, so a 2.33:1
banner would cut more of the tall grass, and the paper margins beside the
vignette are empty cream. Only the asset changes; the README alt text and
credit are already correct.

Verified with `python3 scripts/check-links.py` and `vole workflow check`.
