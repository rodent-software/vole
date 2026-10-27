---
title: "P0: Validate configuration and guard dev_login"
state: closed
author: keenan
created: 2026-10-27T00:35:57Z
labels:
  - auth
  - deployment
  - p0
  - security
assignees:
  - keenan
---
## Why

`forge/config/config.go` accepts dangerous combinations. `dev_login` only checks that `http_addr` is loopback. Behind a proxy that rewrites `Host` to `127.0.0.1`, `isLoopbackRequest` can return true for a public request, signing everyone in as the development account.

## Scope

- [ ] Add `Config.Validate()` invoked at startup.
- [ ] Validate `public_url` as a bare `https://host[:port]` with no userinfo/path/query when used for WebAuthn.
- [ ] Validate `pages_domain` as a bare DNS suffix.
- [ ] Refuse `dev_login` when `public_url` or `https_addr` is set; require an explicit dev-only opt-in.
- [ ] Require HTTPS `public_url` when `open_registration` is enabled.
- [ ] Validate sizes, lease, page settings, ACME directory URL, and `open_registration_role`.
- [ ] Fail startup on unsafe combinations; warnings are not enough.

## Acceptance

- A config with `dev_login` plus a public URL or HTTPS listener does not start.
- A proxy-style `Host: 127.0.0.1` cannot create a dev session.
