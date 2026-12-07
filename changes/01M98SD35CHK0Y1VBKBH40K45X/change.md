---
title: "Keep the README header edges soft"
state: merged
author: keenan
base: main
head: c5ee4f5b7f61befcebdca3166f2f808ec58aaaca
head_ref: docs/xanthognathus-header
closes:
  - 01M98RYS8YT5WPAGWA9E4AK7WF
created: 2026-12-07T17:39:10Z
merged_base: c639e746b0b98cf675275e5e17db22750e1c6e78
merged_head: c5ee4f5b7f61befcebdca3166f2f808ec58aaaca
merged_by: keenan
merged_at: 2026-12-07T17:42:46Z
---
The 1600×1143 header crop cut the right side through the tall grass. The plate's
paint fades out toward the right margin, but the crop stopped at x=4537 while
the wash continues to about x=4800, leaving a hard cut on the right and natural
fades on the left and bottom.

Extend the crop to the right fade and add the matching paper at the top to keep
the 1600×1143 output. The scene is about 6% smaller, but the left, right and
bottom borders all fade into the paper now. The output dimensions and the
README text are unchanged.

The previous #450 landed the swap with the old crop; this request only replaces
the asset. Verified with `python3 scripts/check-links.py` and
`vole workflow check`.
