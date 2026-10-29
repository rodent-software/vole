---
title: "Show a spinner while a form post is in flight"
state: merged
author: keenan
base: main
head: 3a068983ae40271962428eff5e2568446b36299d
head_ref: submit-loading-state
created: 2026-10-29T17:23:58Z
merged_base: 628d45239eb09af4e46c9dc779d30144e96c7e6f
merged_head: 3a068983ae40271962428eff5e2568446b36299d
merged_by: keenan
merged_at: 2026-10-29T17:24:42Z
---
## Why

Merge and Update base/head both write to the repository and can leave the browser waiting. Without a pending state the button looks idle, so a second click can accidentally run the mutation again. The same applies to other native POST actions that do real server work.

## What changed

- A native POST form disables its submit button(s) as soon as it is submitted, so a second run cannot be triggered.
- After 150 ms the button icon becomes a spinner, so a fast save does not flash a loader.
- A cancelled submission restores the buttons, and `pageshow` restores them after a back/forward-cache restore.
- GET forms and HTMX forms are left alone; `data-no-busy` is an escape hatch.
- This covers Merge, Update base/head, and other native POST actions such as release writes, repository create/rename/delete, settings saves, and opening a change request.

## Checks

- `node --check server/web/static/app.js`
- `go test ./...`
- `./vole workflow check`
