---
title: "Refuse a protected-ref pattern that can never match"
state: merged
author: keenan
base: main
head: 93c7cae8ebb7d6d853dca476851e2bd0cbe10079
head_ref: validate-protected-patterns
closes:
  - 01M6YWA6FVN5DPSZ4ZBDNDYCHR
created: 2026-11-09T02:15:40Z
merged_base: 46f8e869197eef09e732f9d7200e9c7d7ab54a71
merged_head: 1c363d536c4db55b6394fe50b04988bc07977757
merged_by: keenan
merged_at: 2026-11-09T04:24:33Z
---
`acl protect` stored any string it was given. `refs/head/main` (singular `head`)
read like a protected branch in `acl show` while the hook compared it against
`refs/heads/main` and matched nothing, so approval gating and required checks were
off on the branch everything lands on — with no signal beyond a line that looked
correct.

## What changed

- `access.ValidateProtectedPattern` / `ValidateProtectedPatterns` in
  `forge/access`, where the rule is stored, accept the two shapes `IsProtected`
  actually understands (an exact ref, or a prefix ending in one `*`) and require
  the ref part to be a name git could store. A pattern that can never match is
  refused, and a singular category is named as the typo it is:
  `protected pattern "refs/head/main" cannot match any ref: did you mean
  "refs/heads/main"?`
- Both surfaces that write the list call it: `acl protect add|set` (the local CLI
  in `cmd/vole/acl.go` and the SSH admin path in `server/ssh/admin.go`) and the
  repository Settings form (`server/web/admin_access.go`). The browser form
  therefore cannot bypass what the CLI learns, and a list with one bad pattern is
  refused whole rather than stored in part.
- A prefix for a namespace with nothing in it yet is still allowed:
  `refs/heads/release/*` is a legitimate rule for the first release branch, and
  `refs/*` is allowed as the deliberately broad rule.
- `docs/cli.md` and `docs/accounts-and-access.md` describe the two shapes and show
  the refusal.

Not done, from the issue's "consider" list: marking, in `acl show`, patterns that
currently match no ref in the repository, and warning at write time when a
pattern matches nothing yet. Both need the repository's ref list and would report
on a legitimate future rule; they are follow-up material, not part of the
acceptance criteria.

## Verification

- `TestValidateProtectedPattern` covers the accepted shapes and the refusals
  (typoed category, missing `refs/`, inner wildcard, empty path component, `..`,
  trailing dot/`.lock`, whitespace), and `TestAcceptedPatternsRoundTrip` checks an
  accepted pattern still round-trips and still protects the refs it names.
- `TestACLProtectRefusesAPatternThatCannotMatch` covers the local CLI: a bad
  pattern fails and stores nothing, a list with one bad entry stores none of it,
  and valid patterns still round-trip through `acl show`.
- `TestRepositoryAccessRefusesAPatternThatCannotMatch` covers the Settings form
  (400 with the suggested ref, nothing stored, valid patterns still save).
- `TestRemoteAdminManagesAccountsAndRepos` now also checks the SSH admin surface.
- `./vole workflow run verify` passes.

Closes #240.
