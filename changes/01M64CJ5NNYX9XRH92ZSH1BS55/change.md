---
title: "Standardize filter rows and add tag selection to the code page"
state: merged
author: keenan
base: main
head: 55615c7a4b8472f8bfccab8048f608978d389821
head_ref: filter-row-standard
created: 2026-10-29T17:50:42Z
merged_base: 3a068983ae40271962428eff5e2568446b36299d
merged_head: 55615c7a4b8472f8bfccab8048f608978d389821
merged_by: keenan
merged_at: 2026-10-29T17:52:42Z
---
## Why

Filter and search controls had drifted apart. The code page kept its branch
picker in the header actions and had no tag picker. Search inputs ranged from
10rem to 18rem. Some filter dropdowns had visible labels and some did not. Text
searches submitted through a "Filter" button, a "Search" button, or Enter alone,
while selects sometimes waited for an explicit click.

## What

- **One filter row.** `.filters` is the only row component: issues, requests,
  activity, code search, and the code page all use it. The code page's one-off
  `.code-filters` is gone.
- **One search width.** `--search-w: 18rem` is shared by page filter rows and the
  global bar, so the field does not resize when moving between surfaces.
- **Labels.** Every filter `<select>` carries a visible `.filter-label`
  (`Label`, `Assignee`, `Actor`, `Branch`, `Tag`).
- **Submission.** Selects apply on change via `data-autosubmit`; the stand-alone
  "Filter" buttons are removed. Text search always ends with the same
  icon-and-"Search" button (the compact global search keeps the icon with an
  accessible name).
- **Code page.** Search, branch selection and the new tag selection sit on the
  shared row under the page header. The tag picker lists tags newest first and
  leaves the branch picker unclaimed when a tag (or commit) is open.
- **HTMX.** `[data-autosubmit]` now calls `requestSubmit()` instead of
  `submit()`, so htmx intercepts the submit and swaps the filtered pane instead
  of forcing a full page load.
- **Mobile.** Filter rows stack at 720px, with labels above their controls
  instead of an 18rem control overflowing a narrow row.

## Tests

- `TestFilterRowsShareOneShape` pins the shared class, labeled selects,
  auto-apply, no per-page Filter buttons, and the uniform Search button.
- `TestCodeBrowserRefPickers` covers the code page row, tag listing, and the
  unclaimed branch picker on a tag page.

## Checks

- `./vole workflow check`
- `./vole workflow run verify` (format, vet, build, packaging, link checks, race tests)
- `go test ./...`
