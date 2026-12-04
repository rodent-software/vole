---
title: "Add a header image to the README"
state: merged
author: keenan
base: main
head: ac2d364f772f24784b5accdb28b895dfec274dbf
head_ref: readme-header-image
closes:
  - 01M9121TP6EJSWC9W9QQMN4KAF
created: 2026-12-04T17:38:07Z
merged_base: de3eec162f93a697575c8bc756bd496fe4020376
merged_head: ac2d364f772f24784b5accdb28b895dfec274dbf
merged_by: keenan
merged_at: 2026-12-04T17:49:40Z
---
Adds the banner proposed on #424.

The asset is a crop of the painted vignette from Audubon's "Wilson's Meadow
Mouse" (Plate XLV, *Viviparous Quadrupeds of North America*, 1846), taken from
the 6539×5705 Missouri Historical Society capture via DPLA. The crop keeps the
full height of the print — sky above the treeline, the farmhouse and fence line,
both voles, and the foreground grass — at 2.33:1, and drops only the plate's
blank paper, the caption block, the page edge, and the colour-control strip. It
is committed at 1600×687 (226 KB) rather than at archival size: the header is
decoration, and a multi-megabyte blob would be in every clone forever.

## Implementation

- `docs/assets/vole-folio-header.webp`, not `docs-theme/assets/`: the theme's
  own README reserves that directory for the theme and puts static page images
  under `docs/assets/`. That tree is also addressable from both renderers, since
  MkDocs copies it into the site beside the theme assets.
- The README uses Markdown image syntax, not an `<img>` tag: `goldmark` drops
  raw HTML before the sanitiser sees it, which would also drop a `width`
  attribute. `docHref` already rewrites the relative path to
  `/<repo>/raw/<ref>/<path>`, so no absolute URL is needed and the image tracks
  the branch it is read from.
- The attribution line under the image names the plate, its number, the year,
  and its public-domain status, with credit to the holding institution.

## Not changed

- `NOTICE`: the plate is public domain and has no licence terms to ship.
  `scripts/check-licenses.py` inventories `server/web/static` only, and
  `docs-theme/assets` is outside it.
- `licenses.toml`: nothing vendored or linked is added.

## Verification

- `vole workflow check` — ok, 3 workflows.
- `vole workflow run verify` — passed in full on the first tip of this branch.
- Rendered at README width before committing; both animals, the grass, and the
  background read clearly at 800–1200 px.
