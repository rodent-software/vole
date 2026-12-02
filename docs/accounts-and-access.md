# Accounts and access

An account owns SSH keys, passkeys, sessions, and roles. SSH keys authenticate
Git writes and remote administration; passkeys authenticate browser sessions.
Both identify the same account, so permissions and audit records do not depend
on which credential you used.

## Create an account

Instance admins create accounts on the host or through remote administration.
For Git access, register an SSH public key:

```sh
vole admin account create alice --key alice.pub --role contributor
```

For a browser-first account, omit `--key`:

```sh
vole admin account create alice
```

Vole prints a one-time enrollment link when `public_url` is configured, or an
enrollment token otherwise. Issue a replacement link for an existing account:

```sh
vole admin account invite alice
```

A new link invalidates the previous one, and each link expires after one use.
Send it through a private channel; whoever uses it can register the account's
first passkey.

Account names are permanent and never reused. They appear in contributor branch
names, access rules, approvals, locks, and metadata authorship. Choose the name
carefully; there is no rename command.

## Browser sign-in

Browser sign-in requires an HTTPS origin:

```toml
public_url = "https://forge.example.com"
```

To enroll and sign in:

1. An instance admin creates the account and sends its enrollment link, or the
   instance enables [open registration](configuration.md#open-registration).
2. The account owner opens the link and registers a passkey such as Touch ID,
   Windows Hello, a phone, or a security key.
3. The owner signs in with that passkey. Vole creates an HttpOnly, Secure session
   cookie and stores only the session token's hash.

From **Account**, a signed-in person can add, rename, or remove passkeys; add or
remove SSH keys; and review sessions. Removing the last passkey is refused when
it is the account's only credential. An SSH key preserves Git access but not
browser sign-in.

If every passkey is lost, an instance admin issues a fresh enrollment link.
There is no password reset. See
[Browser credential security](reference/accounts-and-access.md#browser-credential-security)
for token, rate-limit, and cloned-passkey protections.

## Roles

A role can be instance-wide or attached to one repository. The effective role is
the highest of the repository default, the account's repository entry, and its
instance-wide role. Instance-wide roles other than `admin` apply only to public
repositories; an instance admin administers every repository.

| Role | Capabilities |
|---|---|
| `none` | No repository access |
| `reader` | Clone, fetch, and browse |
| `contributor` | Read, discuss, push the account's own contributor branches, and open requests from them |
| `runner` | Contributor, plus run jobs, report checks that count, and publish sites and artifacts |
| `maintainer` | Runner, plus push shared branches, triage, approve requests, and manage repository secrets |
| `admin` | Maintainer, plus manage access, push protected branches, override locks, and repair metadata |

A new repository is private: its default role is `none` and it has no account
entries, so only instance admins can read it. Anonymous visitors receive `404`
for private repositories. Create one public with `--visibility public`.

Publish a repository by giving everyone read access:

```sh
vole admin acl set-default-role demo reader
```

Make it private again with `none`. Explicit account entries remain unchanged.

## Grant repository access

Inspect and change repository rules with:

```sh
vole admin acl show demo
vole admin acl set-role demo alice maintainer
vole admin acl set-role demo bob contributor
vole admin acl set-role demo carol reader
vole admin acl set-role demo carol none
```

`none` removes the explicit repository entry. It does not lower an instance-wide
role. The accepted role names are `none`, `reader`, `contributor`, `runner`,
`maintainer`, and `admin`. The older spellings `read`, `contribute`, and
`maintain` are still accepted, as are `contrib` and the historical `write`.

`runner` sits between `contributor` and `maintainer`. It is the CI identity: it
may lease and run jobs, report checks that count, and publish the repository's
site and declared artifacts. It is above `reader` and `contributor`, so it can
clone and use its own contributor branch, but it cannot push a shared branch,
triage, or approve. Maintainers and admins are runners implicitly.

Set an instance-wide role on the account instead:

```sh
vole admin account role alice maintainer
vole admin account role bob none
```

Repository admins can use **Settings → General** for repository fields and
visibility. Instance admins use **Settings → Access** for role entries, branch
protection, required issues, and runner roles. Maintainers use **Settings →
Secrets** for repository secret names and versions; values are never displayed
there.

## Contributors and their branches

A contributor's Git branches live below their account namespace:

```text
refs/heads/contrib/<account>/<branch>
```

For example, `alice` can push
`refs/heads/contrib/alice/fix-docs`, including rebases and deletion within that
namespace. The account cannot push `main`, tags, shared branches, or another
account's namespace.

Contributors can also write permitted issue and change-request records on the
`vole` branch. Pre-receive validates those files against the same authorship and
capability rules as the browser.

CI for a contributor branch waits until a maintainer chooses **Allow CI** for
the exact commit. That decision executes the proposed workflow and image builds
and delivers any declared repository secrets. Review all of them before allowing
a run. Every new tip needs a new decision.

## Remote administration

Grant the first instance admin on the host:

```sh
vole admin account grant-admin alice
```

That account can then administer the instance over SSH:

```sh
vole admin --remote ssh://git@forge.example.com:2222 account create bob --key bob.pub
vole admin --remote origin repo create demo
vole admin --remote origin acl set-role demo bob admin
vole admin --remote origin acl set-default-role demo reader
vole admin --remote origin --json account list
```

An instance admin can manage every account and repository. Vole refuses to
remove or retire the last active instance admin. Backups, garbage collection,
and index rebuilds remain host-only operations.

In the browser, instance admins use **Admin** for status, accounts, runners,
configuration, and the audit log. The account directory's **Manage** action
opens role, credential, session, enrollment, and retirement controls.

Check the account and effective repository role for your current key:

```sh
vole whoami
vole whoami --role
```

## Bot accounts

Create a bot when automation needs an attributable identity:

```sh
vole admin account create coding-agent \
  --bot --key agent.pub --role contributor
```

A bot cannot sign in to the browser or become an instance admin. Its repository
role otherwise works like a person's: a `contributor` bot uses contributor
branches and waits for CI approval, a `runner` bot runs this repository's jobs
and publishes their declared outputs without gaining shared-branch write, and a
`maintainer` bot can push shared branches and receive declared secrets.

A workflow with `acts-as: coding-agent` receives a credential created for that
run instead of using the bot's long-lived key. A runner process uses its bot's
ordinary key to lease work; jobs cannot use a per-run credential to lease more
work. See [`acts-as`](reference/workflow-reference.md#acts-as) and
[The runner's account](runner.md#the-runners-account).

## Manage credentials and sessions

Instance admins can inspect and revoke credentials:

```sh
vole admin account list
vole admin account add-key alice --key alice-work.pub
vole admin account rm-key alice SHA256:<fingerprint>
vole admin account credentials alice
vole admin account rm-credential alice <credential-id>
vole admin account sessions alice
vole admin account revoke-sessions alice
vole admin account revoke-sessions --all
vole admin account retire alice
```

Retirement immediately disables keys and deletes sessions while preserving the
account's name and history. Revoke all sessions after restoring an old account
database.

Account data lives in `data/instance.db`, with the access rules and release
channels. Back it up consistently:

```sh
vole admin db backup backup
```

## Profiles and the user directory

`/-/u` lists accounts, and `/-/u/<name>` shows an account's activity. Counts and
events include only repositories the current reader may access. Retired profiles
remain available because issues and reviews still refer to their names.

Writing `@name` in an issue, comment, change request, or release note links to
that profile. Unknown names and mentions inside code samples remain plain text.
See [Profiles and privacy](reference/accounts-and-access.md#profiles-and-privacy).

## Next

- [Access-control details](reference/accounts-and-access.md) — credential,
  session, profile, and concurrent-rule behavior.
- [Configuration](configuration.md#open-registration) — configure public
  registration.
- [Operations](operations.md#back-up-an-instance) — back up the account
  database.
