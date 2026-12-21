---
title: "Simplify the repository card pin control"
state: merged
author: keenan
base: main
head: c0a9b22aeb5bb0c3c54b07cfa0d20eb33d3bca25
head_ref: fix-repo-pin-control
created: 2026-12-21T22:29:52Z
merged_base: 23075c8106ec98dd4485ac4586e0d93f45fe1c5c
merged_head: c0a9b22aeb5bb0c3c54b07cfa0d20eb33d3bca25
merged_by: keenan
merged_at: 2026-12-21T22:35:20Z
---
## Summary

- Replace the text Pin/Unpin button on repository cards with a compact 28px icon-only toggle.
- Move the toggle to the top-right corner beside “Updated … ago”, keeping the footer for repository chips and language.
- Remove the duplicate “Pinned” chip; the toggle’s accent active state and Unpin action communicate the pinned state.
- Keep the action available to assistive technology through the button’s `title` and `aria-label`.

## Verification

- `go test ./... -count=1` passes.
- `vole workflow check` was previously failing on the existing `.vole/workflows/*.yaml` `guest` field, so `vole workflow run verify` was not run locally.
