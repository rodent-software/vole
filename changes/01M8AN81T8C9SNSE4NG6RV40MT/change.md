---
title: "Fix Firefox 403 on account-page forms"
state: merged
author: keenan
base: main
head: c4e9d9571b41c4d47a6467987fea4f522e6e98d5
head_ref: fix-firefox-origin-null
closes:
  - 01M8AN4K0NWPEQ5CKQ934M5FV5
created: 2026-11-26T00:49:18Z
merged_base: 6c6949205afafd6c57a17b91f734d7085dbe9968
merged_head: c4e9d9571b41c4d47a6467987fea4f522e6e98d5
merged_by: keenan
merged_at: 2026-11-26T00:55:19Z
---
## Cause

`noStore` marked the account, sign-in, registration, and invitation pages with
`Referrer-Policy: no-referrer`. Firefox submits a form from a `no-referrer`
document with `Origin: null`, even when the page and the form action are the same
origin. `sameOriginRequest` deliberately refuses the opaque origin, so every form
on those pages got a 403 before the handler ran.

This was observed while adding an SSH key from Firefox on macOS: the POST body
carried the correct `csrf` and `key` fields and the account page was freshly
loaded at the canonical URL, but the request still failed. A plain HTML page with
the same referrer policy reproduced `Origin: null` outside Vole.

## Change

- `noStore` now sends `Referrer-Policy: same-origin`. That still sends nothing to
  another site, while Firefox sends the real origin and the existing origin lock
  accepts it.
- The opaque origin remains refused. This fixes the page rather than weakening
  `sameOriginRequest`.
- A refused form now names the reason: a foreign origin, or a page left open
  through an earlier session, instead of a bare `bad request`.

## Verification

- Reproduced the `Origin: null` behaviour in headless Firefox, then added an SSH
  key through the account form in Firefox against a local instance: the POST
  carried the real `Origin` and returned 303 with the key on the account.
- Added `TestAStaleAccountFormSaysToReload` and updated the auth-page header
  assertions.
- `vole workflow check` passes.
- `vole workflow run verify` passes every step, including the race test suite.

The same build was smoke-tested on the live instance and adding an SSH key from
Firefox then worked.

closes: 01M8AN4K0NWPEQ5CKQ934M5FV5
