---
title: "Accept unique entity ID prefixes in web URLs"
state: merged
author: keenan
base: main
head: 1e89f10c5a7e3e71b0fcda190cc5231e804ce008
head_ref: fix/web-ulid-prefixes
created: 2026-12-27T22:52:44Z
merged_base: 3a74ab0870ffec089d9f0e75cd08d2d717dea4c2
merged_head: 6fe40b1f5e8a71180da8c5848edf606c12fc1958
merged_by: keenan
merged_at: 2026-12-27T23:09:24Z
---
Make browser URLs for issues and change requests accept a unique ULID prefix,
matching the CLI's prefix resolution, and redirect reads to the canonical
full-ID URL.

The web handlers previously looked entities up by exact ULID only, so a URL such
as `/vole/changes/01MAWST6` returned 404 even though `01MAWST6` is an unambiguous
prefix of the change request. CLI commands already accept unique ULID prefixes.

## Changes

- Add `index.Store.EntityPrefix`, which resolves a unique 4–26 character
  Crockford-base32 prefix to the full entity ID and kind. It normalizes case,
  rejects malformed/wildcard input before querying, and refuses ambiguous or
  unknown prefixes.
- Add `Web.IssueIDPath` / `Web.ChangeIDPath` route wrappers:
  - GET routes redirect a unique prefix to the canonical full-ID path,
    preserving tab/attachment suffixes and query strings.
  - Write routes resolve a unique prefix into the canonical path value before
    the handler runs, so writes mutate the full entity rather than a literal
    prefix path.
  - Prefixes resolving to the other entity kind, ambiguous prefixes, malformed
    prefixes, and unknown prefixes return 404.
  - Full canonical ULIDs take the existing direct path with no extra lookup.
- Wrap all issue and change-request routes carrying `{id}` (detail pages, edit
  pages, tabs, attachments, comments, approvals, merges, and state/target/label
  writes).
- Add index tests for unique prefixes, lowercase input, ambiguity, exact IDs,
  invalid/LIKE-wildcard prefixes, and cross-repository isolation.
- Add an end-to-end server test covering issue/change GET redirects, tab
  suffix/query preservation, kind mismatch, ambiguity, malformed input, and a
  write through a prefix URL.
- Document the browser prefix redirect in `docs/issues.md`.

## Verification

- `go test ./forge/index ./server/web`
- End-to-end `TestEntityIDPrefixRoutesRedirectToCanonicalURLs`
- Link check and strict MkDocs build
