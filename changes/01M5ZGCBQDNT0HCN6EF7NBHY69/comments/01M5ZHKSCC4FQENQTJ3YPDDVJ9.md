---
author: keenan
created: 2026-10-27T20:42:46Z
reply_to: ""
---
Artwork replaced; the description above is partly superseded.

The first version wrapped a raster rat in an SVG so the badge could follow the
theme (#171717 in light, #e7e8ea in dark) and baked a 22px-and-up derivation of
it. Two things sank it: the drawing was a knock-out, so at 16 pixels the rat was
the page colour and read as a smudge in a dark tab bar, and the theme inversion
meant two files plus a media query for every use.

The final version is a dark rounded tile with a white face — a self-contained
mark that needs no theme swap at all. It ships as three PNGs (`logo.png` 128,
`favicon-32.png`, `favicon-16.png`) derived from the source by removing only the
white page around the tile with a fuzz flood fill from the corner; the face stays
opaque because the tile encloses it. Each is square and centred, so a browser
never letterboxes the 31-pixel-tall crop the trim produces.

The description's "theme adaptation, and why" section can be read as history: the
CSS in this change is now three lines that size the image, and `logo.svg` is gone.
Checked at 16, 32, 128 and at the header's 22 CSS px, composited on both
`--bg-panel` and the light page.
