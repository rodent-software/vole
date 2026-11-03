---
title: "Answer whoami --role from the repository's rules"
state: merged
author: keenan
base: main
head: eec0e60344bf5686fc278ba5a8415dc0777ba9e2
head_ref: whoami-role
created: 2026-11-03T20:28:07Z
merged_base: f422c24f3da7435829feef44444dbce884db3789
merged_head: eec0e60344bf5686fc278ba5a8415dc0777ba9e2
merged_by: keenan
merged_at: 2026-11-03T20:41:06Z
---
## Why

A role is per repository, so `vole whoami` cannot print one role without first
knowing which repository is meant. The default answer stays the account name
because scripts such as `-a "$(./vole whoami)"` depend on it; the role is an
explicit question.

## What changed

`vole whoami --role` prints the effective role the key holds on the repository
named by the remote:

```sh
vole whoami          # keenan
vole whoami --role   # admin
```

- The client sends the current remote's repository path to the server's
  `vole-whoami` verb.
- The server resolves the repository's ACL: its default and per-account rules,
  with the instance-wide role applied where the repository is public.
- A private repository the account cannot read is reported as not found, the same
  as a fetch, rather than revealing the repository or a role.
- A run credential may ask only about its own repository.
- The default `vole whoami` response is unchanged.

The CLI help, `AGENTS.md`, `CONTRIBUTING.md`, and the account, CLI and
getting-started docs point at the new query.

## Verification

- `go test -tags sqlite_fts5 ./...`
- New `TestWhoAmIRoleAnswersFromTheInstance` covers the repository owner, a
  maintainer, a private repository hidden from a stranger, and the public default
  role.
- `python3 scripts/check-links.py`
- `./vole workflow check`
