# Configuration settings

Vole loads settings from one TOML file and fills omitted fields with the values
below. For common setups and configuration discovery, see
[Configuration](../configuration.md).

## Settings

| Setting | Default | What it does |
|---|---:|---|
| `data_dir` | `"./data"` | Repositories, databases, stored files, logs, and the audit log |
| `secrets_key` | `<data_dir>/secrets.key` | Key that seals repository secrets; store backups apart from the database |
| `http_addr` | `"127.0.0.1:8080"` | Web and anonymous Git listener; with `https_addr`, ACME challenges and HTTPS redirects |
| `https_addr` | empty | Automatic HTTPS listener; setting it enables ACME |
| `ssh_addr` | `"127.0.0.1:2222"` | SSH listener in `tcp` mode, and the host and port clone URLs carry |
| `ssh_listen` | `"tcp"` | How SSH is served: `"tcp"` by this process, `"socket"` through the system sshd, `"none"` |
| `ssh_user` | `"git"` | Account in clone URLs; with `ssh_listen = "socket"`, the account sshd runs the forced command as |
| `ssh_public_host_key_file` | empty | sshd's public host key, which a CI job verifies when sshd is the front door |
| `ssh_max_connections` | `64` | Simultaneous SSH connections; excess connections close before handshake |
| `ssh_max_git_processes` | `16` | Git processes across all SSH connections |
| `ssh_handshake_timeout_seconds` | `20` | Maximum time for an SSH handshake |
| `ssh_socket` | `/run/vole/ssh.sock` on unix, `%ProgramData%\vole\ssh.sock` on Windows | Socket `vole ssh-exec` reaches `vole serve` on when sshd authenticates; keep it outside `data_dir` |
| `instance_name` | `"Vole"` | Instance heading, document titles, and brand-link accessible name |
| `instance_repo` | `"vole-instance"` | Repository that supplies instance customization; empty disables it |
| `public_url` | empty | Canonical browser origin; HTTPS enables passkey sign-in |
| `acme_email` | empty | Contact address sent to the certificate authority |
| `acme_domains` | empty | Certificate host names; empty uses the host in `public_url` |
| `acme_cache_dir` | `<data_dir>/acme` | ACME account key and certificates |
| `acme_directory_url` | Let's Encrypt production | ACME directory; use staging or a private CA for testing |
| `dev_login` | empty | Development-only loopback browser identity; requires `dev_only` |
| `dev_only` | `false` | Explicit acknowledgment required by `dev_login` |
| `open_registration` | `false` | Allow visitors to create accounts with passkeys; requires HTTPS `public_url` |
| `open_registration_role` | `"none"` | Instance-wide role for self-registered accounts on public repositories |
| `max_blob_bytes` | `104857600` (100 MiB) | Largest single file accepted in a push |
| `receive_max_bytes` | `1073741824` (1 GiB) | Largest whole push accepted by Git |
| `lfs_object_max_bytes` | `2147483648` (2 GiB) | Largest single LFS object |
| `lfs_warn_bytes` | `5242880` (5 MiB) | Warn about a larger binary committed outside LFS; `0` disables the warning |
| `repo_max_refs` | `0` (no limit) | Branches and tags in one repository |
| `repo_max_metadata_entries` | `0` (no limit) | Issue, change, comment, approval, and release files in one repository |
| `repo_max_metadata_bytes` | `0` (no limit) | Total size of metadata files in one repository |
| `repo_max_bytes` | `0` (no limit) | Git objects in one repository; further pushes are refused above it |
| `repo_max_lfs_bytes` | `0` (no limit) | LFS objects, CI logs, and run artifacts in one repository, checked on upload |
| `contributor_writes_per_hour` | `300` | Browser writes per hour for `contributor` accounts; trusted roles are not budgeted |
| `git_http` | `true` | Anonymous smart-HTTP clone, fetch, and LFS downloads |
| `git_http_max_concurrent` | `16` | Simultaneous anonymous reads; excess requests receive `503` and `Retry-After` |
| `git_http_max_per_client` | `8` | Simultaneous reads per client address; `0` disables this per-client rule |
| `git_http_client_ip_header` | empty | Trusted-proxy header containing the client address |
| `git_http_timeout_seconds` | `600` | Maximum duration of one anonymous clone, including its Git process |
| `lease_seconds` | `60` | Time a runner can hold a job without checking in before requeue |
| `max_jobs_per_repo` | `0` (no limit) | Jobs one repository may run at once |
| `pages_domain` | empty | Site suffix `<repo>.<pages_domain>`; empty disables sites |
| `pages_ref` | `"pages"` | Branch served as a repository website |
| `pages_procs` | `4` | Git reader processes per active site |
| `pages_cache_bytes` | `33554432` (32 MiB) | Memory used to cache site files |

`max_blob_bytes` applies to each file in a push. `receive_max_bytes` caps the
whole incoming pack before refs move.

## Anonymous read limits

Smart HTTP serves anonymous clone, fetch, and LFS downloads. Pushes always use
SSH. The default limits bound both total and per-address work:

```toml
git_http = true
git_http_max_concurrent = 16
git_http_max_per_client = 8
git_http_client_ip_header = "X-Forwarded-For"
git_http_timeout_seconds = 600
```

A request above the global limit receives `503` and `Retry-After` rather than
joining a queue. `git_http_max_per_client = 0` disables only the per-address
rule. `git_http_timeout_seconds` bounds the whole clone and its Git process.

Behind a trusted proxy, `git_http_client_ip_header` identifies the header that
carries visitor addresses. Vole uses its last entry, which the nearest proxy
appends. The same address keys browser sign-in rate limits. Without a proxy,
leave the setting empty so clients cannot choose their own limit identity.

Set `git_http = false` to remove the anonymous HTTP transport. SSH continues to
serve Git. HTTP LFS downloads are disabled with the transport, so `git lfs` can
report missing objects for clients that relied on them.

Release tarballs have a separate concurrency bound; the smart-HTTP timeout does
not apply to those downloads.

## Refused configurations

Vole validates configuration before opening listeners and reports all detected
problems together.

| Refused when | Reason |
|---|---|
| `dev_login` without `dev_only` | Credential-free development sign-in must be explicit |
| `dev_login` with `https_addr` | Development sign-in cannot use a network HTTPS listener |
| `dev_login` with a non-loopback `public_url` | A published origin is not a development instance |
| `dev_login` with a non-loopback `http_addr` | Automatic sign-in is limited to the local machine |
| `open_registration` without an HTTPS `public_url` | WebAuthn credentials require a secure origin |
| `open_registration_role = "runner"` | Self-registration cannot grant CI trust or output publishing |
| `open_registration_role = "admin"` | Self-registration cannot grant instance administration |
| `public_url` with a user, path, query, or fragment | The value must be an origin to which links can be appended |
| `pages_domain` that is not a bare DNS suffix | Site routing matches the request host against this suffix |
| `receive_max_bytes` below `max_blob_bytes` | No push could contain a permitted file |
| `https_addr` without `acme_domains` or `public_url` | Vole has no certificate host name |
| `acme_email` that is not one address | The certificate authority needs one contact address |
| `acme_directory_url` that is not HTTPS | Certificate renewal requires a secure directory URL |
| A negative size, lease, or limit | Negative resource limits are invalid |

## Instance data

The data directory contains both authoritative state and derived indexes. Do not
treat every database as disposable.

There are two SQLite files. `instance.db` holds everything that has to be
restored together: accounts, keys, sessions, access rules, locks, release
channels, CI queue and history, and the sealed secret rows.
`index.db` is derived and can be rebuilt. `vole admin db list` prints them with
that classification.

Before release channels joined the account database, it was `data/users.db`; see
[Upgrade to the instance database](../operations.md#upgrade-to-the-instance-database).

| Data | Where it lives | Can Vole rebuild it? |
|---|---|---|
| Repositories | `data/repos/<name>.git` | No; Git is the source |
| Issues, changes, approvals, and release pointers | The `vole` branch in each repository | No; Git is the source |
| CI runs, steps, queue state, artifact pointers, and contributor CI approvals | `data/instance.db` | No; back it up |
| Accounts, roles, keys, passkeys, sessions, access rules, locks, release channels, and sealed secrets | `data/instance.db` | No; back it up |
| Web, activity, and search indexes | `data/index.db` | Yes, with `vole admin index rebuild` |
| CI attempt logs | `data/logs/` | No; back them up |
| LFS files and build artifacts | `data/lfs/` | No; stored by content |
| Privileged-action history | `data/audit.log` | No; it is the audit record |
| Repository secrets | The `secrets` tables in `data/instance.db`, sealed by `data/secrets.key` | No; back up both and store the key separately |
| SSH host key | `data/ssh_host_ed25519_key` | No; back it up |
| ACME account key and certificates | `data/acme/` | No, but Vole can request new certificates |

Git holds repository and collaboration history. SQLite holds accounts, CI state,
release channels, and derived indexes. A clone does not contain accounts, permissions, CI history,
or stored artifacts. [Operations](../operations.md#back-up-an-instance) turns
this inventory into backup and restore procedures.
