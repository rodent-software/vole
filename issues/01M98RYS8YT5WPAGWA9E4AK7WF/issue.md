---
title: "Use the yellow-cheeked meadow mouse plate for the README header"
state: closed
author: keenan
created: 2026-12-07T17:31:21Z
labels:
  - web
assignees:
  - keenan
---
Replace the README header's Wilson's meadow mouse plate with the same series'
yellow-cheeked meadow mouse plate, and crop it so the edges match.

The plate's paint fades into the paper on the left, right and bottom. The
original 1600×1143 crop stopped at x=4537, before the right fade ended, so the
right border was a hard cut through the tall grass while the other borders
faded out.

## Source

- After J. W. Audubon, *Yellow-cheeked Meadow Mouse* (*Arvicola xanthognathus*),
  Plate CXV of *The Viviparous Quadrupeds of North America*, lithographed and
  coloured by J. T. Bowen, 1847.
- Public domain. Missouri Historical Society, record N08830, contributed via
  DPLA. The archival scan is 5584×5113.
- Extend the crop to the right fade at x≈4800 and add matching paper at the top
  to keep the 1600×1143 output. The scene is about 6% smaller.

## Scope

- Replace `docs/assets/vole-folio-header.webp`.
- Keep the README alt text and credit line.
- No `NOTICE` or `licenses.toml` change.

## Acceptance criteria

- All four image borders sit in the plate's fade or paper; no hard cut on one
  side.
- The image stays 1600×1143.
- `vole workflow check` and the Markdown link check pass.
