---
title: "Edit issue and change details in place"
state: merged
author: keenan
base: main
head: 802e0e52533746522b3e65b953e5cc0141aa70b9
head_ref: web/inline-details-edit
closes:
  - 01M6M6PY0NWQ813CKSQBBW03ZK
created: 2026-11-04T21:20:06Z
merged_base: 90f1ab59b21594c67213835c2cc3449d514fc2af
merged_head: 802e0e52533746522b3e65b953e5cc0141aa70b9
merged_by: keenan
merged_at: 2026-11-04T21:45:31Z
---
## What

The issue and change pages now edit their title and description in place. **Edit**
swaps the heading to a text input and the description card to a text area; Save
posts through the existing metadata writer and replaces only those two regions.
The discussion, sidebar, and any other open state stay where they are.

The standalone `/edit` page remains as the fallback when the browser does not run
the page script.

## Why

A typo fix should not cost a navigation, and a refused change should not make the
reader retype it. Comments already work this way. Closes #189.

## Details

- `detailsEdit` carries the open state, the typed values, and the refusal message
  for the page's title and description.
- An HTMX save returns `issue_details_update` or `request_details_update`: the
  description swaps into the form's target, and the page head (title and actions)
  swaps out of band. The change's alert swaps out of band as well, so the
  response has only one primary region.
- A refused inline write comes back with the form open, the typed title and body
  intact, and the reason above the field.
- Prefilled edit text areas size themselves to their content on opening and after
  an HTMX swap. They keep `resize: vertical`, so the reader can still make one
  taller or shorter. Comment edits get the same sizing; empty comment composers
  keep their fixed starting height.
- The no-script edit pages use the same sizing for their prefilled description.

## Tests

`TestIssueAndChangeDetailsCanBeEditedInTheBrowser` now also checks the in-place
markup, the HTMX response for an issue and a change, the out-of-band title, and a
refused write that keeps the typed body. The existing plain-form and permission
checks are unchanged.

`vole workflow check` and `vole workflow run verify` both pass, and the page
script passes `node --check`.

## Checklist

- [x] Relevant checks pass
- [x] Docs updated for both surfaces
- [x] Copy and controls match the comment editor's behaviour
