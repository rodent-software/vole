---
title: "Remove the merge confetti and canvas-confetti"
state: merged
author: keenan
base: main
head: 8032d15aa32facad8f21fad931187520ee81c02b
head_ref: contrib/keenan/remove-merge-confetti
created: 2026-11-03T18:47:21Z
merged_base: ac541b268df7626894acdb3405a886a0f0d7cc4a
merged_head: 8032d15aa32facad8f21fad931187520ee81c02b
merged_by: keenan
merged_at: 2026-11-03T18:48:50Z
---
## Why

Landing a change ended with a burst of confetti drawn from a vendored copy of
canvas-confetti. The celebration was the only consumer of that library, its
license file, and the `?merged=1` flag the landing redirect carried so a reload
would not replay it. The request page already shows the result: the change is
merged, with the commit it landed as.

Removing it drops roughly 900 lines of vendored JavaScript and one more asset to
keep licensed and patched.

## What changed

- Delete `server/web/static/confetti.browser.js` and
  `server/web/static/canvas-confetti.LICENSE`.
- Remove the loader and burst from `app.js`, and the test that guarded it.
- Remove the library from `NOTICE` and the static-asset comments.
- Stop adding `?merged=1` after a landing. The redirect now goes to the plain
  request page.

The separate `?merging=1` flag for merge-when-ready is unchanged.

## Verification

- `go test -tags sqlite_fts5 ./server -run 'TestLandingRedirectsToTheRequestPage|TestStatic'`
- `python3` asset check against `NOTICE` reports no findings
- `./vole workflow check`
