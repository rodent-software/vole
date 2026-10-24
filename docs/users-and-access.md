# Users and access

Vole has no password database and no login screen. Your SSH key is your identity:
the same key you use to push. That means one less account system to maintain, and
one less password to protect.

## Accounts and keys

An account has a permanent id and a name you can change. Access rules and
approvals are attached to the permanent id, so renaming an account does not break
anything.

Names are never reused. When you retire an account, its keys stop working and its
name stays reserved. An old reference can never silently point at a different
person.

Account data lives in `data/users.db`. It also holds repository access rules and
file locks. Nothing in the file is secret. Vole reloads it every few seconds, so
key changes and retirements take effect without restarting the server.

```sh
vole admin user create alice --key ~/.ssh/id_ed25519.pub
vole admin user add-key alice --key ~/.ssh/id_ed25519_work.pub
vole admin user list
vole admin user rm-key alice SHA256:...
vole admin user rename alice a-alice
vole admin user retire alice
vole admin user backup backup/users.db
```

`user create` requires the first key and writes the account and key together.
`user add-key` adds another key; use it to rotate credentials without changing
the account id that access rules and approvals refer to.

To see which account the current remote's key belongs to:

```sh
vole whoami
vole whoami --id
```

## Remote administration

By default, server management commands run on the host. To use them from another
machine, mark an account as an **instance admin** and pass `--remote`:

```sh
vole admin user grant-admin alice
vole admin --remote ssh://git@forge.example.com:2222 user create bob --key bob.pub
vole admin --remote origin repo create demo --owner bob
vole admin --remote origin acl default demo read
```

An instance admin is not the same as a repository admin. A repository admin can
manage that repository's branches and reviews; an instance admin can create users
and repositories and change access rules anywhere. Only instance admins may use
`--remote`.

The first instance admin must be granted on the host. Vole refuses to remove or
retire the last active instance admin, so a remote mistake cannot lock everyone
out. Add `--json` to any remote command for a machine-readable response:

```sh
vole admin --remote origin --json user list
```

Backups, garbage collection, and index rebuilds stay on the host; they are
recovery operations, not remote administration.

## Roles

Each repository has a default role for everyone and optional roles for specific
accounts.

| Role | What it allows |
|---|---|
| `none` | No access |
| `read` | Clone, fetch, and browse the repository |
| `write` | Push normal branches and work with issues and change requests |
| `admin` | Manage access, push protected branches, override locks, and repair metadata |

A new repository is private. Its default role is `none`, and its owner is an
admin. Private repositories return `404` to anonymous visitors, so people cannot
tell whether they exist.

To publish a repository, give the default role `read`:

```sh
vole admin acl default demo read
```

## Changing access

```sh
vole admin acl show demo
vole admin acl set demo alice write
vole admin acl set demo bob read
vole admin acl default demo read
vole admin acl protect demo refs/heads/main
vole admin acl approvals demo 2
vole admin acl checks demo on
vole admin acl runners demo ci-runner-1
```

- `set` gives one account a role.
- `default` changes the role for everyone else. `read` or higher makes the
  repository public.
- `protect` replaces the list of protected branch patterns. Admins can still push
  to them directly.
- `approvals` sets how many approvals a protected branch needs. `0` means
  admin-only.
- `checks` requires CI checks to pass before a protected branch can be updated.
- `runners` names the accounts whose CI results this repository trusts. Admins
  always count. See [CI](ci.md#who-can-run-jobs-and-report-results).

## When rules are checked

Every rule is checked before Vole accepts a push. If a push breaks a rule, none of
its branches move.

That includes protected branches, approvals, required checks, file size limits,
locks, issue formatting, and the CI runner allowlist. Privileged actions — such as
an admin force-push, a lock override, a user change, or a merge through review —
are written to `data/audit.log`.

For the reasoning behind this design, see
[Architecture](architecture.md#trust-your-key-is-your-identity). For file locks, see
[LFS § Locking](lfs.md#locking-files).
