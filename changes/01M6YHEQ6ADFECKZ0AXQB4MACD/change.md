---
title: "Polish the change request details: no repeated merge target, tighter target pickers"
state: merged
author: keenan
base: main
head: 33e4e54f4e2b174b72132f1008667308d3e9e350
head_ref: request-details-polish
created: 2026-11-08T21:36:27Z
merged_base: 8916b12f7a6c676be715b4274404007796f68ea2
merged_head: 87ebcc5acc932073d9446769f0b2d8b52e02f0a7
merged_by: keenan
merged_at: 2026-11-08T21:37:31Z
---
Two presentation fixes on the change request page.

**Changes**

- The Changes panel no longer appends `· merged into <base>` to the file
  count. The header above it already states the merge target and commit, so
  the panel was repeating a status next to an unrelated number. A merged
  request with no diff keeps the `Already merged into <base>.` fallback,
  which explains why there is nothing to show.
- The base and head pickers and the Update button now sit closer together.
  The global `label { margin: 10px 0 }` rule applied to each `.target-field`,
  stacking 20px between the selects; the action row added 8px on top. The
  fields zero that margin and the action gap drops to 6px, leaving the 4px
  grid gap and the 3px label-to-select gap as the only separation.

**Verification**

- `./vole workflow check`
- `./vole workflow run verify` (format, vet, build, licenses, links, race tests)
