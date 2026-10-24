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
vole user create alice
vole user add-key alice --key ~/.ssh/id_ed25519.pub
vole user list
vole user rm-key alice SHA256:...
vole user rename alice a-alice
vole user retire alice
vole user backup backup/users.db
```

To see which account the current remote's key belongs to:

```sh
vole whoami
vole whoami --id
```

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
vole acl default demo read
```

## Changing access

```sh
vole acl show demo
vole acl set demo alice write
vole acl set demo bob read
vole acl default demo read
vole acl protect demo refs/heads/main
vole acl approvals demo 2
vole acl checks demo on
vole acl runners demo ci-runner-1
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
