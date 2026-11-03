---
title: "Document where each role may push a change branch"
state: merged
author: keenan
base: main
head: a781cd9b72583eb0a18d875c879cc76873572e5e
head_ref: docs/role-branch-namespace
created: 2026-11-03T18:50:43Z
merged_base: ade5c28b4c5236c2786825eaf723d0752dd1e0a9
merged_head: f422c24f3da7435829feef44444dbce884db3789
merged_by: keenan
merged_at: 2026-11-03T18:53:20Z
---
## Why

Opening the recent changes, the workflow assumed a `contribute` account and put
the branches under `refs/heads/contrib/keenan/`. This account is an admin. The
guides described the contributor namespace as if it were the way to open a
change, rather than one role's namespace, so nothing told a maintainer or admin
that an ordinary branch was the right place.

`docs/accounts-and-access.md` also said the CLI needed `maintain` for issues,
comments and changes. Pre-receive applies the same per-path rules as the browser,
so a `contribute` account can use those commands from its own branch.

## What changed

- `CONTRIBUTING.md`: say where a feature branch goes by role before the Git
  loop, and scope the contributor bullets to `contribute` accounts and
  `refs/heads/contrib/` branches.
- `docs/change-requests.md`: replace the contributor-only opening section with
  the branch rule for `contribute` and for `maintain`/`admin`, then keep the
  maintainer CLI example.
- `docs/accounts-and-access.md`: correct the CLI capability paragraph.
- `docs/getting-started.md` and `docs/cli.md`: say a `contribute` account's
  branches live under the namespace, not "contributor branches" generally.

## Verification

- `python3 scripts/check-links.py`
- `./vole workflow check`
