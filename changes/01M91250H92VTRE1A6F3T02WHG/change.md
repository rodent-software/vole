---
title: "Add a header image to the README"
state: open
author: keenan
base: main
head: 631f03395a5506ae2096bf8ed278db41c217d763
head_ref: readme-header-image
closes:
  - 01M9121TP6EJSWC9W9QQMN4KAF
created: 2026-12-04T17:38:07Z
---
Adds the banner proposed on #424.

The asset is a 3:1 crop of the painted scene from Audubon's "Wilson's Meadow
Mouse" (Plate XLV, *Viviparous Quadrupeds of North America*, 1846), taken from
the 6539×5705 Missouri Historical Society capture via DPLA. The crop drops the
plate margins, page edge, and colour-control strip, so only the two voles, the
grass, and the treeline remain. It is committed at 1600×533 (188 KB) rather than
at archival size: the header is decoration, and a multi-megabyte blob would be
in every clone forever.

## Implementation

- `docs-theme/assets/vole-folio-header.webp` sits beside `vole-head.png`, the
  existing brand art.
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
- `vole workflow run verify` — passed in full on this tip.
- Rendered the crop at README width before committing; both animals, the grass,
  and the background read clearly at 800–1200 px.
