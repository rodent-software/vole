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
yellow-cheeked meadow mouse plate.

The Wilson's plate is cropped to 2.33:1, which cuts the painted vignette to a
band. The yellow-cheeked plate's painted area is only 1.37:1, so it cannot make
a wide banner without losing some of the scene. Use a 2:1 crop at 1600×800,
centered on the animals: it keeps all three voles, the rock and the mountains,
cuts only the tips of the tallest grass and the empty foreground, and stays
close to the previous 687-high banner.

## Source

- After J. W. Audubon, *Yellow-cheeked Meadow Mouse* (*Arvicola xanthognathus*),
  Plate CXV of *The Viviparous Quadrupeds of North America*, lithographed and
  coloured by J. T. Bowen, 1847.
- Public domain. Missouri Historical Society, record N08830, contributed via
  DPLA. The archival scan is 5584×5113.
- Crop the painted vignette and export at 1600×800.

## Scope

- Replace `docs/assets/vole-folio-header.webp`.
- Update the alt text and credit line in `README.md`.
- No `NOTICE` or `licenses.toml` change: the plate is public domain and nothing
  vendored is added.

## Acceptance criteria

- The repository front page renders the new plate above the title.
- The credit names Plate CXV, the 1847 date, and the Missouri Historical Society.
- `vole workflow check` and the Markdown link check pass.
