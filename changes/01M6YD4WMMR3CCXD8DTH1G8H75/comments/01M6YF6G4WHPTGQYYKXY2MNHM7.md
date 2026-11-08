---
author: keenan
created: 2026-11-08T20:57:00Z
reply_to: ""
---
Fixed the missing face detail.

The ring-only outline left the light head blank. The dark layer behind it is now a slightly expanded **solid** silhouette instead of a ring:

- Its expansion gives the thin outside outline.
- The eye, mouth, and inner-ear holes in the light fill show the dark layer through.
- The open whisker gaps still show the bar.
- Thickness is unchanged (about 0.75px at 30px).

Swapped `vole-head-outline.png` for `vole-head-solid.png`. Head moved to `8f0f3e8`; `./vole workflow run verify` passes.
