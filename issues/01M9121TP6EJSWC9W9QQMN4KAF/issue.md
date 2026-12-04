---
title: "Add a header image to the README"
state: closed
author: keenan
created: 2026-12-04T17:36:23Z
labels:
  - web
assignees:
  - keenan
---
The README opens straight into the `# Vole` heading with no visual
identification. On the repository front page the project reads as a wall of
prose, and nothing carries Vole's identity above the fold. The docs site has
`docs-theme/assets/vole-head.png`, but the README itself has no image at all.

Add a wide header image above the title, taken from a public-domain plate of the
animal the project is named after.

## Proposed asset

`docs-theme/assets/vole-folio-header.webp` — 1600×533 (3:1), 188 KB:

- After J. J. Audubon, *Wilson's Meadow Mouse* (Plate XLV), *The Viviparous
  Quadrupeds of North America*, 1846. Lithographed and coloured by J. T. Bowen.
- Public domain. Digitised by the Missouri Historical Society (record N08570),
  contributed via DPLA.
- Cropped from the 6539×5705 archival capture to the painted scene, so no plate
  margins, page edges, or colour-control strip are included.

## Scope

- Add the asset under `docs-theme/assets/`, beside the existing brand art.
- Insert a Markdown image at the top of `README.md`, above `# Vole`, with a
  descriptive alt text and an attribution line beneath it.
- Use Markdown image syntax rather than an `<img>` tag: the renderer drops raw
  HTML, and relative image paths are already rewritten to
  `/<repo>/raw/<ref>/<path>` by `docHref`.

## Notes

- No `NOTICE` entry: the plate is public domain and carries no licence terms,
  and `scripts/check-licenses.py` inventories `server/web/static` only.
- No `licenses.toml` change: nothing vendored or linked is added.
- The image is committed at display resolution, not at archival size, so the
  repository does not carry a multi-megabyte blob for a header.

## Acceptance criteria

- The repository front page renders the banner above the project title.
- The attribution line names the source plate and its public-domain status.
- `vole workflow check` and the `verify` workflow pass.
