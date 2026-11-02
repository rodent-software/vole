---
author: keenan
created: 2026-11-02T02:23:21Z
reply_to: ""
---
Fixed the colour system: a mark was one hue in shades of itself, which is far too
little variation for an avatar.

- **The sky** is still the account's tone (one of the seven grounds).
- **The hills** now take other tones from the same seven, picked from a
  name-seeded shuffle and never the sky's own hue. Each is shaded toward the
  palette's darkest ground rather than toward black, which darkens it and keeps
  different hues looking like one landscape.

So every mark has at least two hues, and most have three plus the disc. Your own
one, which was clay and four shades of clay, is now clay with an olive hill, a
slate hill and a moon.

Colour sets go from **21 per theme** to **3,150** — 7 skies × (30 two-hill orders
+ 120 three-hill orders) × 3 discs — before ridge height, radius and disc position
vary them further.

To keep one palette rather than two, the seven grounds moved to `:root`; a tone
class now points at one, and the bundle reads all seven from `vole.css`.

`vole workflow run verify` passes; previewed the rendered output at 20px and 52px
on both themes as before.
