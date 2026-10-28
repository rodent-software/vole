---
title: "Fix HTMX inline-style CSP and Prism worker parsing"
state: merged
author: keenan
base: main
head: ac00929fcb2269e874a0b7c0e6868885f57723ce
head_ref: fix-prism-htmx-csp
created: 2026-10-28T16:34:42Z
merged_base: a76b2f38cb6692f7fe88c83e4552205d398f30df
merged_head: ac00929fcb2269e874a0b7c0e6868885f57723ce
merged_by: keenan
merged_at: 2026-10-28T16:36:42Z
---
## Why

Two browser errors broke syntax highlighting and violated the CSP:

- HTMX injects a `<style>` element for its indicator classes, which `style-src 'self'` blocks.
- Prism installs its own worker message handler that calls `JSON.parse(event.data)`, but `prism-worker.js` posts structured objects. Every highlight job logged `SyntaxError: JSON.parse: unexpected character` before the worker's own handler ran.

## What changed

- Added an `htmx-config` meta tag that sets `includeIndicatorStyles: false`.
- Moved HTMX's indicator rules into `vole.css`, so the stylesheet remains the only style source.
- Set `disableWorkerMessageHandler: true` on Prism in `prism-worker.js`; the worker already owns its message path.
- Added regression tests for both fixes.

## Verification

- `vole workflow check`
- `vole workflow run verify` (format, vet, build, govulncheck, packaging, links, race tests)
- `go test ./... -count=1`
