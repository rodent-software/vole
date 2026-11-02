---
author: keenan
created: 2026-11-02T18:03:28Z
reply_to: ""
---
Slice 1 is up for review as #155 (`01M6EPW9GMEXNH8F4BWDRXBTBH`): the encrypted store, `vole secret list|set|get|rm`, the Settings tab section, and the audit trail. It covers the store and people-side checkboxes in `## Scope`, plus the `docs/architecture.md`, `docs/operations.md`, `docs/configuration.md`, `docs/cli.md` and `docs/accounts-and-access.md` edits.

Two notes for review:

- The page is reachable by a maintainer now, not only an admin. The admin fields stay hidden, and the two tests that asserted 404 for a maintainer were changed to assert that the page opens and the admin controls are absent.
- `get` writes the value with no trailing newline so a redirect is exact; a piped `set` drops one newline, because otherwise `echo token | vole secret set …` would store the line ending.

Slice 2 is next: the `secrets:` field, lease delivery, and the warning line. It is not in this change, so the CLI help and the settings copy describe only what exists today.
