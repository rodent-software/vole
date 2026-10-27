---
title: "P1: Harden auth, sessions, and invite-token handling"
state: closed
author: keenan
created: 2026-10-27T00:35:59Z
labels:
  - auth
  - p1
  - security
assignees:
  - keenan
---
## Why

- `LoginBegin` / `RegisterBegin` reveal whether an account exists.
- Auth/invite/ceremony endpoints have no rate limits; `ceremonyStore.put` has no size cap.
- `checkCSRF` can call `r.ParseForm()` before a body limit on `Logout` and on passkey JSON endpoints.
- Invite tokens live in `/invite/{token}` paths and are logged by middleware/server-error logging and proxy access logs.
- Session lookup accepts arbitrarily long cookie values and stores an unbounded `User-Agent`.
- HSTS is only set when passkeys are enabled, not whenever TLS is active.

## Scope

- [ ] Add per-IP and per-account rate limits for login/register/invite/ceremony.
- [ ] Cap the ceremony map and expire aggressively.
- [ ] Return generic failures for unknown accounts vs accounts without passkeys.
- [ ] Wrap `r.Body` with `MaxBytesReader` before `checkCSRF`; require `X-Vole-CSRF` on JSON endpoints; make `Logout` use `beginPost`.
- [ ] Add `Cache-Control: no-store`, `Pragma: no-cache`, and `Referrer-Policy: no-referrer` to invite/auth/account pages.
- [ ] Redact invite tokens from logs.
- [ ] Cap session tokens at the expected length; truncate stored `User-Agent`.
- [ ] Set HSTS whenever serving HTTPS.
- [ ] Decide and document passkey clone-warning policy.

## Acceptance

- Auth endpoints are rate-limited and body-bounded.
- Invite tokens are absent from logs.
- `dev_login` cannot be triggered through a proxy.
