---
title: "change update cannot edit a request's title or description"
state: closed
author: keenan
created: 2026-11-30T18:59:20Z
labels:
  - bug
assignees:
  - keenan
---
`vole change update` cannot edit a request's title or description, even though the
metadata layer supports it and the format documents it as a feature.

`metadata.SetRequestDetails` already replaces a request's title and description,
and its comment says so deliberately: the prose is not what an approval names
(base and head are), so correcting a typo does not invalidate approvals, and it
stays possible after the request is closed or merged. `docs/reference/change-requests.md`
documents this: "The author or a maintainer can correct the title and description
without changing the base or head."

The CLI does not expose it. `change update` accepts only `--base`, `--head`, and
`--closes`, so there is no command-line way to fix a typo in a title or body after
opening the request. The parallel `issue edit` command accepts `--title`, `-m`, and
`-F`, so this is an inconsistency, not a deliberate restriction.

Acceptance criteria:

- `vole change update <id> --title <title>` replaces the title; `-m <text>` or
  `-F <file>` replaces the description.
- Editing the prose leaves base, head, and any approvals untouched.
- The edit works on a closed or merged request, the same as `SetRequestDetails`.
- `docs/cli.md` is regenerated, and a test covers the prose edit.
