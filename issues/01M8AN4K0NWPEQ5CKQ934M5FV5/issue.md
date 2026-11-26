---
title: "P1: Firefox sends Origin: null on no-store pages, so web forms get 403"
state: closed
author: keenan
created: 2026-11-26T00:47:24Z
labels:
  - bug
  - p1
  - web
assignees:
  - keenan
---
## Problem

Every page marked `noStore` — the account page, sign-in, registration, and
invitation pages — sends `Referrer-Policy: no-referrer`. Firefox submits a form
from a `no-referrer` document with `Origin: null`, even for a normal top-level
same-origin POST. `sameOriginRequest` deliberately refuses the opaque origin, so
the write gets a 403 before the handler reads the form.

Observed end to end on the live instance with Firefox on macOS: adding an SSH
key from `/-/account` always returned 403. The POST body contained the correct
`csrf` and `key` fields, and the page was freshly loaded at the canonical URL.
A Playwright Firefox run against a local instance reproduced it; a plain HTML
page with the same `Referrer-Policy` reproduced the `Origin: null` header
outside Vole.

## Acceptance criteria

- `noStore` pages send `Referrer-Policy: same-origin`, which still sends no
  referrer to another site.
- A Firefox form POST from the account page carries the real `Origin` and an
  SSH key can be added.
- `sameOriginRequest` keeps refusing the opaque origin; the fix is the page
  header, not relaxing the origin lock.
- Tests assert the header on the auth pages and the account page.
