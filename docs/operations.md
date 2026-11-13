# Operations

Use these runbooks to protect and recover a Vole instance. Repository history is
only part of the state: accounts, CI records, logs, secrets, artifacts, and host
keys live beside the repositories and need their own backup plan.

## Production baseline

Before exposing an instance, verify these controls:

- **Set the canonical origin.** Use an HTTPS `public_url` and either Vole's ACME
  listener or a TLS proxy that preserves `Host`. See
  [Configuration](configuration.md#public-url).
- **Separate the write transport.** Firewall SSH on port 2222 to people who need
  it. Keep shell SSH and Vole Git SSH as distinct services.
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

Back up all authoritative state, not only `users.db`. The procedure below creates
an application copy in `backup/` and stores the secrets-encryption key separately
in `key-backup/`. Run it from the instance directory containing `vole.toml` and
`data/`, as an account that can read all instance files and write the backups.
Install SQLite's `sqlite3` command-line tool before using this procedure; the
Vole package's SQLite library dependency does not provide that tool.

For a point-in-time copy, stop writes first. On a packaged installation:

```sh
sudo systemctl stop vole
```

Stopping the service interrupts web and Git access. If you cannot stop it, use
the online-safe database backup commands below and clone each repository instead
of copying a live repository directory.

1. Create private backup directories:

   ```sh
   install -d -m 0700 backup key-backup
   ```

2. Copy the account and CI databases consistently:

   ```sh
   vole admin account backup backup/users.db
   sqlite3 data/runs.db ".backup 'backup/runs.db'"
   sqlite3 data/secrets.db ".backup 'backup/secrets.db'"
   ```

   These commands preserve SQLite WAL contents. A plain file copy of a live
   database can miss recent transactions.

3. Copy repositories and stored files:

   ```sh
   cp -a data/repos backup/
   cp -a data/lfs backup/
   cp -a data/logs backup/
   cp -a data/acme backup/ 2>/dev/null || true
   cp data/ssh_host_ed25519_key backup/
   cp data/audit.log backup/
   ```

   `data/index.db` is derived and does not need a backup. `data/runs.db` is
   authoritative CI history and queue state; do not omit it.

4. Copy the key that decrypts repository secrets to separate protected storage:

   ```sh
   install -m 0600 data/secrets.key key-backup/secrets.key
   ```

   If `secrets_key` names another path, copy that file instead.

   A copy containing both `secrets.db` and `secrets.key` is effectively a copy
   of plaintext. Losing the key makes the restored secret database unreadable.

5. Restart a packaged service:

   ```sh
   sudo systemctl start vole
   ```

6. Move both backups off the machine and restrict access to them. Record which
   backup holds the encryption key and test the restore procedure below.

The account backup contains public keys and hashes of session and enrollment
tokens, not plaintext sessions or passwords. Treat it as private because it also
contains account metadata and access rules.

## Restore an instance

Stop the service before replacing its state. Restoring over a running instance
can mix files from different points in time.

1. Stop Vole and prepare an empty data directory:

   ```sh
   sudo systemctl stop vole
   ```

2. Restore these paths from the same backup:

   ```text
   data/users.db
   data/runs.db
   data/secrets.db
   data/secrets.key
   data/repos/
   data/lfs/
   data/logs/
   data/ssh_host_ed25519_key
   data/audit.log
   data/acme/                 # when automatic HTTPS is enabled
   ```

   Restore `secrets.key` from its separate protected copy. Ensure the restored
   files belong to the service account and private keys have mode `0600`.

3. Rebuild derived repository and search indexes:

   ```sh
   vole admin index rebuild
   ```

4. Revoke browser sessions carried by the restored account database:

   ```sh
   vole admin account revoke-sessions --all
   ```

   Restored sessions must not outlive the cookies and revocation state of the
   system they came from.

5. Start Vole and verify account sign-in, an SSH clone, a repository page, CI
   history, a stored artifact, and any hosted sites:

   ```sh
   sudo systemctl start vole
   ```

If the account database is unrecoverable, repositories remain usable, but you
must recreate accounts, keys, passkeys, and access rules. If `runs.db` is lost,
current refs can be queued again, but finished CI history and in-flight work are
lost.

## Audit log

`data/audit.log` records roster and key changes, access rules, forced overrides,
admin commands, sessions, and pushes. Each tab-separated record has:

```text
timestamp	action	actor	subject	detail
```

Actions use lower-case dotted names such as `acl.update`, `push.force`, and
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
and stored records. It does not restore `data/runs.db`, accounts, secrets, logs,
or artifacts.

## Security notes

- Restrict the SSH host key and `secrets.key` to the Vole user. Vole creates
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
- [Where data lives](architecture.md#where-data-lives) — authoritative and
  derived storage.
- [Load testing](load-testing.md) — measure route and resource behavior before
  changing limits.
