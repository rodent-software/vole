# Access-control details

This reference defines credential storage, browser-session protections, profile
privacy, and concurrent access-rule behavior. For account and role procedures,
see [Accounts and access](../accounts-and-access.md).

## Identity and credential storage

An account's permanent name is its identity. Access rules, contributor refs,
approval paths, file locks, CI records, and metadata authors all use that name.
There is no separate mutable display identifier. Retiring an account keeps its
row and reserves the name so historical references cannot resolve to a new
person.

`data/instance.db` stores accounts, instance roles, SSH keys, passkeys, enrollment
links, browser sessions, repository access rules, file locks, and release
channels. SSH and passkey credentials store public keys.
Session and enrollment tokens are stored only as hashes.

Vole reloads the roster every few seconds, so key changes and retirement take
effect without restarting the server. Git commit author fields are text supplied
by the committer; they do not prove an account and are not used for access
control.

## Browser credential security

New passkeys are discoverable credentials and require user verification. The
username field supports WebAuthn conditional UI through
`autocomplete="username webauthn"`; the username-first form remains available
for unsupported browsers and older credentials.

Enrollment links are single-use and expire. Issuing another link invalidates the
previous one. The token travels in the URL fragment:

```text
https://forge.example.com/-/invite#<token>
```

Browsers do not send fragments to the server, proxy access logs, or referrers.
Older `/-/invite/<token>` links redirect into this form, and Vole redacts the old
path in its logs.

Session cookies are HttpOnly and Secure, and the database stores only token
hashes. Retiring an account deletes its sessions. Removing a passkey deletes
sessions created by that passkey, including the session used for removal.
Renaming a passkey changes only its display label. Removing a final credential
is refused; an SSH key counts as a remaining Git credential even though it does
not provide browser sign-in.

Sign-in, registration, enrollment, and passkey creation are rate-limited by
client address, with an additional account-name budget for sign-in. Ceremonies
expire after five minutes and their in-flight store is bounded. Excess requests
receive `429` and `Retry-After`. Behind a trusted proxy, configure
`git_http_client_ip_header` so limits use visitor addresses rather than the
proxy's address.

Unknown, retired, and passkey-less account names receive the same initial
assertion response as valid accounts. A generic failure appears only after the
ceremony, preventing the first response from enumerating accounts.

A passkey signature counter must advance. A non-advancing nonzero counter can
indicate a cloned credential, so Vole refuses sign-in and records
`auth.clone-warning`. Authenticators with broken counters can remain locked out
until an admin removes the credential. Synced passkeys that always report zero
follow WebAuthn's separate rule and do not trigger this refusal.

Open registration creates an account and its first passkey without an admin.
Its configured instance-wide role applies only to public repositories. Accepted
self-registration roles are `none`, `reader`, and `contributor`; `runner`,
`maintainer`, and `admin` require an explicit admin grant. Registration has no
email verification.

## Access-rule evaluation

The effective repository role is the highest of:

- the repository default role;
- the account's explicit repository entry;
- the account's instance-wide role.

Instance-wide `reader`, `contributor`, `runner`, and `maintainer` do not open
private repositories. Instance-wide `admin` administers all repositories,
including private ones. A repository entry can raise an instance-wide role but
cannot lower it.

Access-rule updates use compare-and-swap. A command or browser form that read an
older rule version cannot overwrite a newer change. Operations that own one
field, such as visibility or one role entry, reread the row and modify only
that field to preserve unrelated concurrent updates.

Repository visibility switches the default role between `none` and `reader`
without changing explicit entries. Private repository paths return `404` to
anonymous readers so existence is not disclosed.

Every push is checked before any ref moves. Browser metadata writes use the same
capabilities and validators as pre-receive. These checks cover protected
branches, approvals, required checks, file limits, locks, metadata rules, and
runner role. Privileged overrides and merges through review are
recorded in `data/audit.log`.

### Protected refs and trusted runners

A protected-branch pattern is an exact ref or a prefix ending in one `*`.
`protect` and related commands use `list`, `add`, `remove`, `set`, and `clear` to
inspect, change one entry, replace the list, or empty it. Admins can push
protected refs directly.

The `runner` role is the CI trust decision. It is ordered between `contributor`
and `maintainer`, so it may lease and run jobs, have its results satisfy required
checks, and publish the repository's site and declared artifacts. It is above
`reader` and `contributor` but below shared-branch writes, triage, and approval.
Maintainers and admins are above it and count as runners implicitly. Retired
accounts stop counting even if their role entries remain.

The retired runner allowlist is read once and folded into the role: an existing
allowlist entry becomes `runner` unless the account already held something
higher. The `acl runners` commands are gone; use `acl set-role <repo> <account>
runner` instead.

### Contributor metadata writes

Contributors can push only their own `refs/heads/contrib/<account>/` namespace
and permitted metadata records. The metadata gate accepts issues, comments, and
requests that the same account could create or manage in the browser. It rejects
other paths and authorship changes.

CI allow decisions name the exact contributor head and are stored in the CI
queue database. A replacement or force-pushed tip waits for another decision.
Allowing a tip authorizes its workflow and image build and grants declared
repository secrets to the job.

## Bot capabilities

Bots have permanent account kinds as well as permanent names. They cannot
receive passkeys or enrollment links, sign in to the browser, or hold the
instance-admin role. Their names are labeled as bots in profiles and the user
directory.

Repository roles otherwise apply normally. A maintainer bot can push shared
branches, trigger CI immediately, manage items permitted by its role, approve
another account's request, and receive declared secrets. A runner bot can lease
and run jobs, report checks, and publish sites and artifacts, but cannot push a
shared branch or approve. A contributor bot is limited to its own namespace and
maintainer-approved CI.

A runner uses the bot's ordinary SSH key to authenticate the runner process. By
contrast, `acts-as:` gives a job a new credential scoped to that repository and
run. The per-run credential cannot perform instance administration, read secret
values directly, or lease work. It expires when the run ends.

Retiring a bot revokes its ordinary key and stops it leasing work. Its historical
issues, changes, and run records retain the bot name.

## Profiles and privacy

The account directory and profiles are public, but repository-derived counts and
activity are filtered for the current reader. Two readers can therefore see
different totals for the same account. Private-repository activity contributes
nothing to a reader who cannot open that repository.

Profiles are derived from `data/index.db`, which combines Git metadata and CI
records; they are not additional account records in `instance.db`. Keys, passkeys,
sessions, and instance roles are not public. An instance admin can see the role
because that account can already manage it.

The directory supports name search, active or retired filters, sortable columns,
and pagination. Filter, order, and page state lives in the URL so a link
reproduces the same view. Both directory and profile pages ask crawlers not to
index them.

`@name` links to an existing account profile in issue, comment, change-request,
and release Markdown. Workflow `mentioned` filters use the same syntax. Unknown
names and code samples are not mentions.
