---
title: "Show open counts and recent open work on the repository overview"
state: merged
author: keenan
base: main
head: a196e404c86a5b9607bd226c7229ffc89a37d47f
head_ref: repo-overview-open-work
created: 2026-10-29T16:14:08Z
merged_base: 0e35a6a00a03201f382c9669d01c2af81f3dbdd5
merged_head: a196e404c86a5b9607bd226c7229ffc89a37d47f
merged_by: keenan
merged_at: 2026-10-29T16:22:18Z
---
## Why

The repository header gave no indication that work was waiting, and the overview sidebar stopped at commits, runs, releases, and contributors. The tabs and the summary now show what is still open, without turning closed or merged history into sidebar noise.

## What changed

- The Issues and Change requests tabs show counts of open records. The counts describe the whole repository, not the currently filtered list.
- The overview sidebar lists the newest five open issues and five open change requests. Each row links to the record and each section links to its full list.
- Issue counts come from the derived index; change requests are read from the metadata branch, where their state lives. A failed read leaves a zero or an empty section rather than failing the page.
- Updated the repository UI plan to describe the overview sidebar.

## Tests

- Added tests for tab counts and overview sections, including closed/merged exclusion, ordering, and the five-item limit.
- `./vole workflow check`
- `./vole workflow run verify`
