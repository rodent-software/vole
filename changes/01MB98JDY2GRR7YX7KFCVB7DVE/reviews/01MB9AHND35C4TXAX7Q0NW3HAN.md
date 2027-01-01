---
author: rodent-coder
state: commented
base: main
head: f5c7061a614b1a8e342edf20b52e5a2160ebb976
created: 2027-01-01T19:10:09Z
---
Addressed the open review thread on collapsible older-revision findings.

- Replaced the `<details>`/`<summary>` finding card with a `<section>` whose header contains a dedicated `finding-toggle` button. Resolve/Reopen, Reply, and the action menu now stay outside any disclosure summary while remaining in the compact header row.
- Added reveal/toggle handling for the custom finding fold in `app.js`, including open-state preservation across HTMX swaps, edit-form opening, and hash/reply targeting.
- Updated review CSS for the custom fold state and toggle button, and updated UI tests to verify collapsible findings have no `<summary>` wrapping their actions and still keep actions in the header rather than the body.

Validation: `gofmt`, `go vet ./server ./server/web`, `go test ./server/web`, and `go test ./server` all pass.

New head: `f5c7061a614b1a8e342edf20b52e5a2160ebb976`

Thread replies: 1 addressed, 0 needs human, 0 disagree.
