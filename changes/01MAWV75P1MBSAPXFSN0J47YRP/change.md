---
title: "Fix Markdown links for change-request ULIDs"
state: merged
author: keenan
base: main
head: d58ad74832622cd772dd7725555976c921c59a31
head_ref: fix/markdown-change-request-links
created: 2026-12-27T22:51:24Z
merged_base: 6fe40b1f5e8a71180da8c5848edf606c12fc1958
merged_head: d58ad74832622cd772dd7725555976c921c59a31
merged_by: keenan
merged_at: 2026-12-27T23:38:52Z
---
Fix `#<ulid>` Markdown references for change requests and align the docs with
the actual reference/merge behavior.

Before this change, `linkCrossReferences` rendered `#<ulid>` as
`/<repo>/issues/<ulid>` unconditionally. A change-request ULID therefore linked
to the issue route and returned 404, while `#42` already used the kind-agnostic
`/<repo>/n/<42>` route.

## Changes

- Render both `#<ulid>` and `#<number>` references through `/<repo>/n/<alias>`.
- Extend the kind-agnostic alias route to accept a full ULID as well as a number.
  It resolves the entity kind from the index and redirects to the issue or
  change-request page; numbers and lowercase ULIDs are normalized as well.
- Update the Markdown reference tests for the new durable-ULID target and add
  alias-handler tests for issue numbers, change-request numbers, issue ULIDs,
  lowercase ULIDs, change-request ULIDs, and unknown/invalid references.
- Clarify in `docs/issues.md` that both link forms resolve to the correct issue
  or change-request page.
- Fix stale docs in `docs/change-requests.md` and `docs/guides/open-source.md`
  that said `vole change merge` required a full ULID; the server accepts the
  number alias (`TestChangeMergeTakesTheNumberAlias`), while the full ULID remains
  the durable reference.

## Verification

- `go test ./server/web`
- Link check and strict MkDocs build
