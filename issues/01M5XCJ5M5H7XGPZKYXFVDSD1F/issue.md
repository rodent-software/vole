---
title: "P1: Harden web transport, URL generation, and CSP"
state: closed
author: keenan
created: 2026-10-27T00:36:01Z
labels:
  - p1
  - security
  - web
assignees:
  - keenan
---
## Why

- `cloneBase` / `lfsObjectBase` derive public URLs from `Host` and `X-Forwarded-Proto`; prefer configured `public_url` or emit relative URLs, and validate trusted proxy headers.
- The CSP still allows inline styles; some security headers are missing.
- Plain-tar archive concurrency is unbounded while gzip is bounded.
- Code search, compare/merge-tree, blame, and history have no request timeouts or semaphores.
- The UI builds `http://<repo>.<pages_domain>` links even when the forge is HTTPS.

## Scope

- [ ] Use configured `public_url` (or relative URLs) for clone/LFS/artifact links.
- [ ] Add `Permissions-Policy`, `Cross-Origin-Opener-Policy`, `Cross-Origin-Resource-Policy`, and `object-src 'none'`.
- [ ] Remove `style-src 'unsafe-inline'` if feasible.
- [ ] Consider an `Origin`/`Referer` check in addition to the CSRF token.
- [ ] Bound plain-tar archive concurrency.
- [ ] Add timeouts/semaphores to search, compare, blame, and history.
- [ ] Serve site links over HTTPS when the forge is HTTPS.
- [ ] Document same-site risk if `pages_domain` shares a registrable domain with the forge.

## Acceptance

- Host-header injection does not change generated download/clone URLs.
- Archive/search endpoints have bounded concurrency and timeouts.
