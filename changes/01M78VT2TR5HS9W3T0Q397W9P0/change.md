---
title: "Load the Prism worker from the static route"
state: merged
author: keenan
base: main
head: 9a9e708c1def7250086e612cdee88e1ea12298ab
head_ref: fix/production-highlighting
created: 2026-11-12T21:49:49Z
merged_base: 1f8afe73515d58c14774878f30f33bfe318d0c3b
merged_head: 3696bd51e923126a236b1b98e6fc066d08e48b21
merged_by: keenan
merged_at: 2026-11-12T21:57:49Z
---
Syntax highlighting is broken on the production forge. `app.js` starts the Prism worker at `/static/prism-worker.js`, but every browser asset is served under `/-/static/`. That request reaches the catch-all 404 page, so the browser refuses the worker for its MIME type (`text/html`) and every blob stays plain.

The page also logs an `EvalError` from HTMX with the `script-src 'self'` policy: HTMX compiles `hx-trigger` filters with `Function()`. The two polling triggers used `[document.visibilityState === 'visible']` for that.

## Changes

- Load the worker from `/-/static/prism-worker.js`.
- Use plain `every 20s` / `every 30s` triggers and pause polling in `app.js` while the tab is hidden, preserving the old visibility condition without eval.
- Set `allowEval:false` in the HTMX config so a future eval-requiring construct is caught.
- Add regression tests for the worker route and MIME type, and a template guard against HTMX eval constructs.
- Update the polling assertions in the change-request and repository-header tests.

## Verification

- `./vole workflow check`
- `./vole workflow run verify` — all jobs passed.
