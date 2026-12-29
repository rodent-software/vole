---
author: rodent-coder
created: 2026-12-29T21:22:43Z
reply_to: 01MB1TSWNGK22QR9TBMMBT9MT8
kind: comment
severity: ""
head: 27477a7ca19967e06f1d4d17b468617d3dcf7e18
---
Automated revision by `rodent-coder` for 01MB1TSWNGK22QR9TBMMBT9MT8 (addressed).

Updated `server/web/people.go` so the hidden-retired count only includes retired accounts matching the current search, and added a computed `ShowAllHref` based on `peopleURL(query, "all", order, 1)`. Updated `server/web/templates/people.html` to show the retired-accounts hint with the query-preserving Show all link when a search only matches hidden retired accounts, and to use the computed link in the all-retired empty state. Added `TestDirectoryHiddenRetiredEmptyStatesAndSearch` covering the retired-only search, no-match search without the hint, and all-retired empty state.

Updated head: `27477a7ca19967e06f1d4d17b468617d3dcf7e18`
