---
title: "Add path-scoped merge policy rules"
state: merged
author: keenan
base: main
head: 3a74ab0870ffec089d9f0e75cd08d2d717dea4c2
head_ref: feature/path-merge-policy
created: 2026-12-27T22:26:50Z
merged_base: 4d6fd27b96cb3b1713398dd7003108f277f0aaa5
merged_head: 3a74ab0870ffec089d9f0e75cd08d2d717dea4c2
merged_by: keenan
merged_at: 2026-12-27T22:57:33Z
---
Add path-scoped merge rules to the repository ACL so changes touching sensitive
paths need explicit path approvals on protected-branch landings.

## Policy model and editing

- Store path rules with the repository ACL in the instance database, not in a
  file under review. Only an instance admin can edit them, so a change request
  cannot rewrite the policy that gates it.
- Add `vole admin acl path list|add|remove|set|clear` locally and over
  `--remote`, plus a **Path merge rules** editor in **Settings → Access**.
  Rules use one quoted line per rule:
  `<pattern> [approvals=<n> | approvers=<a,b>] [role=<maintainer|admin>] [human]`.
- Support repository-relative glob patterns: `*`, `?`, and character classes
  within one segment; a whole `**` segment matches zero or more segments.
  Patterns are validated at write time, as are duplicate patterns, role minimums,
  approval/approver exclusivity, account names, and limits.
- Count rules require distinct eligible approvals from active accounts at
  `maintainer` or `admin`; named rules require every named account. `human`
  refuses bot accounts as approvers, using the roster's account kind wired into
  the ACL store in both the server and pre-receive hook.
- Rules are additive with the global approval count and with each other. Every
  rule matched by any changed path must be satisfied. Retired/demoted accounts
  and stale base/head approvals stop counting through the same eligibility rules
  as ordinary approvals.
- Admin bypass for protected branches is unchanged, and rules apply only to
  protected-branch landings; unprotected branches remain governed by push access.

## Enforcement

- Compute changed paths for fast-forward and merge landings with `diff-tree`
  without rename detection, so both sides of renames, deletions, additions, and
  modifications are matched. Handle branch creation/deletion through the existing
  tree.
- Evaluate path rules in the shared landing gate used by the pre-receive hook,
  browser merge, `vole change merge`, and merge-when-ready. A path refusal names
  the rule, its approval requirement, and current progress.
- Carry satisfied path rule patterns into the merge result and audit records.
- Show matched path rules and progress in the request Approvals sidebar and
  `vole change show`; mark a change list row that satisfies the normal count but
  still lacks path approvals as **Waiting for path review**. Live updates include
  the rules.

## Tests and docs

- Access tests for glob semantics, invalid patterns, rule-line parsing/formatting,
  canonical normalization, JSON round-trip, matching/dedup, role/human/named
  approver eligibility, and rejection paths.
- Landing tests for path-blocked pushes and landings, named approvers, human-only
  rules rejecting bot approvals, additive rules, unaffected paths, and deleted or
  renamed protected paths.
- Server/admin integration tests for local CLI, remote SSH CLI quoting, raw admin
  API, web settings save/validation, request page display, change-list status,
  and pre-receive hook refusal until path approvals are present.
- Document path rules in Accounts and access, Change requests, the
  software-factory guide, and regenerate `docs/cli.md`.
- Verification: full tests and race tests pass; coverage 69.4% (min 68.5%);
  golangci-lint clean; Windows vet and macOS build pass; docs strict build and
  link checks pass.
