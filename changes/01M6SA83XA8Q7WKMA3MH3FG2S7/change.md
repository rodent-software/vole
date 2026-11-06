---
title: "Bound sign-in inputs and keep private responses out of shared caches"
state: merged
author: keenan
base: main
head: 25343521418945b250da2fb29d27cffe34ee2a6e
head_ref: security-review-fixes
closes:
  - 01M6S78Y7EQY596Y9TQRSNRVSE
  - 01M6S7936QAYM9TMSCXCYP2CF9
created: 2026-11-06T20:54:18Z
merged_base: 8fb7aabf534adf208cd795724b1e3d287dc62f5a
merged_head: 806106f267a6530d46be348bc7cff3a3e464e44f
merged_by: keenan
merged_at: 2026-11-06T20:56:54Z
---
## Summary

Fixes the two P1 findings from the internal review on #106.

## #209 — sign-in input bounds

- `LoginBegin` validates the account name before it reaches the per-account
  rate limiter or the ceremony store. An invalid name gets the same decoy as an
  unknown account, under one fixed limiter key, so the response shape does not
  change and the input cannot decide the table's size.
- `AddPasskeyBegin` caps the label before the ceremony stores it, and
  `validateCredential` bounds the label, transports, attachment, and attestation
  type before the roster stores them.
- Rate-limit keys are hashed to a fixed size when longer than 256 bytes; the
  proxy client-address header is capped at 64 bytes before it is used as a key
  or written to the log; expired limiter entries are swept every 1024 keys
  instead of only at the 65,536-key cap.

## #210 — private response caching

- A new `downloadCacheControl` asks the repository's ACL: public repositories
  stay `public, max-age=300`, private ones become `private, no-store`.
- It is applied to release artifacts, source archives, run artifacts, and raw
  file downloads.
- `render` now defaults templated pages to `private, no-cache`; the auth,
  account, and run-log pages still set `no-store` and keep it.
- `docs/operations.md` production baseline explains what a caching proxy or CDN
  may keep and that the directives must not be stripped.

## Tests

- New bounds for oversized labels and credential fields, a hashed rate-limit
  key, a capped client address, and an oversized login name.
- A templated page carries a private cache directive.
- A private repository's release artifact, archive, and run page/artifact are
  authorized but not publicly cacheable; a public artifact still is.

`vole workflow check` and `vole workflow run verify` pass.
