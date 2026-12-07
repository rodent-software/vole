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
yellow-cheeked meadow mouse plate, so the header uses a plate whose painted
vignette is 1.37:1 and can sit at the same 1600×1142 height as Paca's header
without cropping away the composition.

## Source

- After J. W. Audubon, *Yellow-cheeked Meadow Mouse* (*Arvicola xanthognathus*),
  Plate CXV of *The Viviparous Quadrupeds of North America*, lithographed and
  coloured by J. T. Bowen, 1847.
- Public domain. Missouri Historical Society, record N08830, contributed via
  DPLA. The archival scan is 5584×5113.
- Crop the painted vignette and export at 1600×1143, matching Paca's 1600×1142
  header.

## Scope

- Replace `docs/assets/vole-folio-header.webp`.
- Update the alt text and credit line in `README.md`.
- No `NOTICE` or `licenses.toml` change: the plate is public domain and nothing
  vendored is added.

## Acceptance criteria

- The repository front page renders the new plate above the title.
- The credit names Plate CXV, the 1847 date, and the Missouri Historical Society.
- `vole workflow check` and the Markdown link check pass.
