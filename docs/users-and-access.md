# Users and access

Vole has no password database. An account has two kinds of credential:

- an **SSH key** for Git over SSH and remote administration;
- a **passkey** for signing in to the browser.

Both resolve to the same permanent account id, so access rules, approvals, and
audit records do not care which one you used.

## Accounts and keys

An account has a permanent id and a name you can change. Access rules and
approvals are attached to the permanent id, so renaming an account does not break
anything.

Names are never reused. When you retire an account, its keys stop working and its
name stays reserved. An old reference can never silently point at a different
person.

Account data lives in `data/users.db`. It also holds passkeys, one-time
enrollment links, browser sessions, repository access rules, and file locks.
Credentials are public keys and session or invite tokens are stored only as
hashes. Vole reloads the roster every few seconds, so key changes and retirements
take effect without restarting the server.

```sh
vole admin user create alice --key ~/.ssh/id_ed25519.pub
vole admin user add-key alice --key ~/.ssh/id_ed25519_work.pub
vole admin user list
vole admin user rm-key alice SHA256:...
vole admin user rename alice a-alice
vole admin user retire alice
vole admin user backup backup/users.db
```

`user create --key` writes the account and its first SSH key together. Without
`--key` (and with no key on stdin), it creates a browser-only account and prints a
one-time enrollment link. `user invite` issues a fresh link for an existing
account. `user add-key` adds another SSH key; use it to rotate credentials
without changing the account id that access rules and approvals refer to.

## Browser sign-in

Browser login uses a passkey (Touch ID, Windows Hello, a phone, or a security
key). It requires `public_url` to be an `https://` URL; Vole refuses to start a
WebAuthn ceremony without a canonical secure origin.

1. An administrator creates the account and gives the person its one-time
   enrollment link, or the server has `open_registration = true` and the person
   creates the account at `/register`.
2. The person registers a passkey.
3. The passkey creates a browser session. The session cookie is HttpOnly and
   Secure; Vole stores only its hash.
4. From **Account**, the person can register another passkey, add or remove SSH
   keys, or review their sessions.

A link is single-use and expires. Issuing a new link invalidates the previous
one. If the person loses every passkey, an administrator issues a new link; there
is no password reset to phish. Retiring an account deletes its sessions
immediately, and removing a passkey deletes the sessions that passkey created.

With `open_registration = true`, `/register` creates a new account and its first
passkey without an administrator. New accounts have no repository-specific ACL
entry; the repository's default role applies. For an open-source project, the
usual setup is a public repository whose default role is `contributor`:

```sh
vole admin acl default demo contributor
```

A registered account can add its own SSH key from **Account**, which is what lets
it push to `refs/heads/contrib/<account-id>/`. Open registration has no email
verification, so leave it off on a private instance unless you want that policy.

Admins can inspect and revoke sessions:

```sh
vole admin user credentials alice
vole admin user rm-credential alice <credential-id>
vole admin user sessions alice
vole admin user revoke-sessions alice
vole admin user revoke-sessions --all
```

`revoke-sessions --all` is the recovery step after restoring an old `users.db`.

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
| `contributor` | Read, file issues and comments, push only `refs/heads/contrib/<account-id>/*`, and open change requests from those branches |
| `maintain` | Everything a contributor can do, plus push shared branches, triage issues, and approve change requests |
| `admin` | Everything a maintainer can do, plus manage access, push protected branches, override locks, and repair metadata |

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
vole admin acl set demo alice maintain
vole admin acl set demo bob contributor
vole admin acl set demo carol read
vole admin acl default demo read
vole admin acl protect demo refs/heads/main
vole admin acl approvals demo 2
vole admin acl checks demo on
vole admin acl runners demo ci-runner-1
```

- `set` gives one account a role. The roles are `none`, `read`, `contributor`,
  `maintain` and `admin`. `contribute` and `contrib` are accepted as aliases for
  `contributor`; `write` is accepted as the historical spelling of `maintain`.
- `default` changes the role for everyone else. `read` or higher makes the
  repository public.
- `protect` replaces the list of protected branch patterns. Admins can still push
  to them directly.
- `approvals` sets how many approvals a protected branch needs. `0` means
  admin-only.
- `checks` requires CI checks to pass before a protected branch can be updated.
- `runners` names the accounts whose CI results this repository trusts. Admins
  always count. See [CI](ci.md#who-can-run-jobs-and-report-results).

## Contributors and their branches

The `contributor` role is for open-source projects that accept outside patches.
A contributor can read, file issues and comments, and open a change request from
the browser. Their Git writes are confined to a branch folder named after their
permanent account id:

```text
refs/heads/contrib/<account-id>/<branch>
```

For example, account `01M5JR2JK29KKMAA1T9MDNTPBP` may push
`refs/heads/contrib/01M5JR2JK29KKMAA1T9MDNTPBP/fix-docs`. They cannot push
`refs/heads/main`, another account's folder, tags, or the `vole` metadata branch.
The pre-receive hook checks the namespace, and rebasing or deleting a branch
inside their own folder is allowed because it is not shared history.

The browser's **Open change request** form lists only the branches the account
may use as a head. The head commit is resolved from that branch; a contributor
cannot name a commit they did not push. A maintainer can approve the request, and
landing it still goes through the same protected-branch gate.

The CLI's `vole issue new`, `vole issue comment` and `vole request new` write the
metadata branch directly, so those commands need `maintain`. Contributors use the
web for those actions.

Contributor branches are ordinary branches except for one rule: CI does not run
for them automatically. A maintainer or admin must choose **Allow CI for this tip** on
the repository page. The approval names the exact commit, so every new push waits
again. Treat runner isolation as part of the trust decision before granting
`contributor` on a public project.

## When rules are checked

Every rule is checked before Vole accepts a push. If a push breaks a rule, none of
its branches move. Browser issue, comment, and approval writes check the same ACL
capability and use the same metadata writers and validation as the CLI.

That includes protected branches, approvals, required checks, file size limits,
locks, issue formatting, and the CI runner allowlist. Privileged actions — such as
an admin force-push, a lock override, a user change, or a merge through review —
are written to `data/audit.log`.

For the reasoning behind this design, see
[Architecture](architecture.md#trust-a-credential-resolves-to-an-account). For file locks, see
[LFS § Locking](lfs.md#locking-files).
