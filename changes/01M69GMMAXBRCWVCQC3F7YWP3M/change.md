---
title: "Require a linked issue when opening a change request"
state: merged
author: keenan
base: main
head: 0789f22ea633bf995417893c0052abb6a36d5520
head_ref: feature/require-linked-issue
closes:
  - 01M69GK1FKFRWJ5MSFZTC6KZTK
created: 2026-10-31T17:38:09Z
merged_base: 73755a56550dc6819b47469fbb08e85e7c7c5d04
merged_head: 6242f46d1e18a58a786cd70a06c60d3816b36d89
merged_by: keenan
merged_at: 2026-10-31T17:39:09Z
---
## What changes

Adds a repository setting that requires at least one linked issue when a new
change request is opened.

- The rule lives with the repository's review policy: **Require a linked issue
  when opening a change** in the Access section of Settings.
- The browser marks Closes as required and refuses an unlinked request.
- The push gate applies the same rule to requests added through the CLI or a
  hand-written metadata commit, so the setting cannot be bypassed.
- Existing requests are unaffected: turning the rule on does not block edits,
  approvals, or landings for requests that are already there.
- Adds `vole admin acl require-issues enable|disable <repo>` and updates the
  access, CLI, and change-request docs.

## Testing

- `./vole workflow check`
- `./vole workflow run verify` (format, vet, build, licenses, govulncheck,
  packages, markdown links, race test suite)

Closes #139
