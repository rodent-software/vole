# Operations

Use these runbooks to protect and recover a Vole instance. Repository history is
only part of the state: accounts, CI records, logs, secrets, artifacts, and host
keys live beside the repositories and need their own backup plan.

## Production baseline

Before exposing an instance, verify these controls:

- **Set the canonical origin.** Use an HTTPS `public_url` and either Vole's ACME
  listener or a TLS proxy that preserves `Host`. See
  [Configuration](configuration.md#public-url).
- **Separate the write transport.** Firewall Vole's SSH port to the people who
  push, and put the system sshd in front rather than exposing a second listener:
  with the [front door](deploy/index.md#put-sshd-in-front-of-vole) there is one
  SSH endpoint on 22, and `vole serve` binds no TCP port of its own.
- **Remove development shortcuts.** Leave `dev_only`, `dev_login`, and
  `open_registration` disabled unless their policies are intentional.
- **Set quotas on shared instances.** Repository ref, metadata, object, and LFS
  quotas default to unlimited. Start with the example in
  [Set resource limits](configuration.md#set-resource-limits) and adjust from
  measurements.
- **Keep anonymous work bounded.** Review HTTP read, SSH connection, file-size,
  and sign-in limits in the [configuration reference](reference/configuration.md).
- **Preserve private responses.** Do not strip `private` or `no-store` headers at
  a caching proxy. Vole already compresses textual responses; avoid double
  compression.
- **Use a separate runner machine.** Keep repository code and job secrets away
  from the forge's account database and host key. See
  [Set up a runner](deploy/runner.md).
- **Retain the packaged sandbox.** Do not run the forge as root to bind a low
  port; grant only `CAP_NET_BIND_SERVICE` as shown in
  [Packages](packaging.md#what-the-package-installs).
- **Ship audit records off-host.** Local append-only files are not tamper-evident.
- **Test a restore.** A backup that has never been restored is an assumption, not
  a recovery plan.

## Back up an instance

Back up all authoritative state, not only the instance database. The procedure
below creates an application copy in `backup/` and stores the secrets-encryption
key separately in `key-backup/`. Run it from the instance directory containing
`vole.toml` and `data/`, as an account that can read all instance files and write
the backups.

For a point-in-time copy, stop writes first. On a packaged installation:

```sh
sudo systemctl stop vole
```

Stopping the service interrupts web and Git access. If you cannot stop it, use
the online-safe database backup command below and clone each repository instead
of copying a live repository directory.

### 1. Create private backup directories

```sh
install -d -m 0700 backup key-backup
```

### 2. Copy the databases consistently

```sh
vole admin db backup backup
```

This writes a consistent copy of the authoritative instance database —
`instance.db` — with `VACUUM INTO`, which preserves SQLite WAL contents while
the instance runs. A plain file copy of a live database can miss recent
transactions, and copying a database without its `-wal` file can roll it back.
The derived `data/index.db` is skipped because it is rebuilt from the
repositories. `vole admin db list` shows both files and which one a backup needs.

### 3. Copy repositories and stored files

```sh
cp -a data/repos backup/
cp -a data/lfs backup/
cp -a data/logs backup/
cp -a data/acme backup/ 2>/dev/null || true
cp data/ssh_host_ed25519_key backup/
cp data/audit.log backup/
```

`data/ssh_host_ed25519_key` is the host key of Vole's own SSH listener. An
instance running the [sshd front door](deploy/index.md#put-sshd-in-front-of-vole)
presents sshd's key instead, so also copy the private half of that:

```sh
sudo install -m 0600 /etc/ssh/ssh_host_ed25519_key backup/ssh_host_ed25519_key.sshd
```

A restore that omits it hands every CI job a key that cannot verify the host.

`data/index.db` is derived and does not need a backup: `vole admin index rebuild`
recreates it from the repositories. The authoritative state is the single
`instance.db` copied by `vole admin db backup`.

### 4. Copy the secrets key to separate protected storage

```sh
install -m 0600 data/secrets.key key-backup/secrets.key
```

If `secrets_key` names another path, copy that file instead.

A copy containing both `instance.db` and `secrets.key` is effectively a copy of
the secret plaintext. Losing the key makes the restored secret rows unreadable.

### 5. Restart a packaged service

```sh
sudo systemctl start vole
```

### 6. Move both backups off the machine

Record which backup holds the encryption key and test the restore procedure
below.

The database backup contains public keys and hashes of session and enrollment
tokens, not plaintext sessions or passwords. Treat it as private because it also
contains account metadata, access rules, CI history, and sealed secret
ciphertext.

## Restore an instance

Stop the service before replacing its state. Restoring over a running instance
can mix files from different points in time.

### 1. Stop Vole and prepare an empty data directory

```sh
sudo systemctl stop vole
```

### 2. Restore these paths from the same backup

```text
data/instance.db
data/secrets.key
data/repos/
data/lfs/
data/logs/
data/ssh_host_ed25519_key
ssh_host_ed25519_key.sshd   # copied from /etc/ssh, front-door instances only
data/audit.log
data/acme/                 # when automatic HTTPS is enabled
```

Restore `secrets.key` from its separate protected copy. Ensure the restored files
belong to the service account and private keys have mode `0600`.

### 3. Rebuild derived repository and search indexes

```sh
vole admin index rebuild
```

### 4. Revoke browser sessions from the restored database

```sh
vole admin account revoke-sessions --all
```

Restored sessions must not outlive the cookies and revocation state of the system
they came from.

### 5. Start Vole and verify the instance

```sh
sudo systemctl start vole
```

Then check account sign-in, an SSH clone, a repository page, CI history, a stored
artifact, and any hosted sites.

If the instance database is unrecoverable, repositories remain usable, but you
must recreate accounts, keys, passkeys, access rules, release channels, and CI
history. Current refs can be queued again, but finished CI history and in-flight
work are lost.

## Upgrade to the instance database

Before this version, the account database was `data/users.db` and release
channels were `data/channels.db`. Both now live in `data/instance.db`. Vole does
not move the file itself: a rename under a running server can lose the `-wal`
file that a hook subprocess still has open, and creating a fresh empty database
beside the old one would look like a successful upgrade.

An instance installed from a release has no `channels.db`; the channel feature
never shipped. Only an instance tracking `main` in that window can have one.

### 1. Stop Vole

```sh
sudo systemctl stop vole
```

### 2. Move the account database

Take the write-ahead file with it. A plain `mv` of the database alone silently
rolls back the transactions still in `users.db-wal`.

```sh
mv data/users.db data/instance.db
mv data/users.db-wal data/instance.db-wal 2>/dev/null || true
rm -f data/users.db-shm
```

### 3. Move any release channels

If `data/channels.db` exists, copy its rows into the new `data/instance.db`, then
delete it with its siblings. The channel table has no foreign keys, so the rows
transfer as they are. This is the one step that needs SQLite's `sqlite3` command
line tool; the Vole package does not install it, and a package-installed instance
never took this branch.

```sh
sqlite3 data/instance.db "ATTACH 'data/channels.db' AS old;
   INSERT OR IGNORE INTO release_channels SELECT * FROM old.release_channels;"
rm -f data/channels.db data/channels.db-wal data/channels.db-shm
```

### 4. Start Vole and verify

```sh
sudo systemctl start vole
```

`vole admin db list` should show `instance.db` as present and authoritative.
Confirm that accounts sign in, a repository page renders, and any channel URL
still resolves. Vole refuses to start while `data/users.db` or
`data/channels.db` is left beside the new file, and says which one to move.

## Audit log

`data/audit.log` records roster and key changes, access rules, forced overrides,
admin commands, sessions, and pushes. Each tab-separated record has:

```text
timestamp	action	actor	subject	detail
```

Actions use lower-case dotted names such as `acl.update`, `push.force`, `channel.set`, and
`session.create`. Fields are escaped and capped at 4 KiB so user-controlled text
cannot add rows or columns. The file is owner-only (`0600`), and Vole rejects
unsafe file types and ownership.

Privileged changes fail closed when their audit record cannot be written.
Ordinary pushes and web metadata writes are already durable in Git, so an audit
write failure is logged rather than making the accepted change appear rejected.
A log that cannot be opened safely prevents `vole serve` and `vole admin` from
starting.

Instance admins can read paginated records at **Admin → Audit log**. Ship an
append-only copy to storage the Vole service account cannot modify. Anyone who
can write the local data directory can alter the local log.

## Restart the server

A clean restart stops new CI leases and waits up to one minute for leased jobs to
report. Jobs that report in time are stored; jobs still running when the
connection closes become eligible for another attempt after their leases expire.

Plan long builds around restarts. For runner shutdown behavior, see
[Stopping a runner](runner.md#stopping-a-runner).

## Clean up stored files

Preview garbage collection before deleting anything:

```sh
vole admin gc --dry-run
vole admin gc --grace 24h
vole admin gc
```

Garbage collection removes unreferenced objects from the shared LFS and artifact
store and repairs repository links into it. Reachable repository files, archived
CI logs, and published artifacts are retained. The default one-hour grace period
protects uploads that have not yet been referenced by a push.

CI logs under `data/logs/` are ordinary files and are not swept. Garbage
collection can run while people push; schedule it when storage growth requires
it rather than as a mandatory daily job.

## Rebuild indexes

`data/index.db` is derived and safe to rebuild:

```sh
vole admin index rebuild
```

This restores repository, issue, change, activity, and search indexes from Git
and stored records. It does not restore `data/instance.db`, accounts, secrets,
logs, or artifacts.

## Security notes

- Restrict the SSH host key and `secrets.key` to the Vole user. With the sshd
  front door the host key is sshd's, and `/etc/ssh/ssh_host_ed25519_key` belongs
  to root. Vole creates
  private state with restrictive modes and tightens unsafe world access at
  startup; startup fails if it cannot protect a required secret.
- Encryption at rest protects a copied secrets database without its key. It does
  not protect values from someone who can read both files on a compromised host.
- Vole authenticates transport credentials and records pushes; it does not sign
  Git commits, approvals, or CI results. A clone alone does not prove who pushed
  a commit.
- The web interface is read-only for anonymous visitors. Git over HTTP is
  read-only even for public repositories.
- Account names remain reserved after retirement so historical references cannot
  resolve to a different person.
- Page-view metrics contain daily totals keyed by account plus an anonymous
  total, not paths, IP addresses, referrers, or user agents.
- Repository secrets are delivered to trusted runners and can be read by the
  people controlling those machines. Container isolation does not change that
  trust relationship.

## Next

- [Packages and upgrades](packaging.md) — upgrade after a restorable backup.
- [Instance data](reference/configuration.md#instance-data) — authoritative and
  derived storage.
