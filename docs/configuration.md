# Configuration

Vole is designed to work out of the box. The defaults are enough for a local
instance. Change them when you want Vole to listen on another address, limit what
people can push, or serve websites.

There is no control panel. One TOML file is the whole configuration.

## A minimal config

```toml
data_dir = "./data"
http_addr = "127.0.0.1:8080"
ssh_addr = "127.0.0.1:2222"
# public_url = "https://forge.example.com"
```

## Which config Vole reads

Local commands look for a config in this order:

1. `--config <path>`
2. the `VOLE_CONFIG` environment variable
3. `./vole.toml`
4. `~/.vole/vole.toml`

If none exists, Vole uses the built-in defaults with `data_dir = "./data"`.
This is why `vole admin init --dir ~/.vole` works from any directory: later
commands find `~/.vole/vole.toml` without repeating the path. For an instance
somewhere else, run commands from that directory, pass `--config`, or set
`VOLE_CONFIG`:

```sh
vole admin --config /srv/vole/vole.toml user list
export VOLE_CONFIG=/srv/vole/vole.toml
vole admin user list
```

## Settings

| Setting | Default | What it does |
|---|---:|---|
| `data_dir` | `"./data"` | Where Vole keeps repositories, databases, stored files, and the audit log |
| `http_addr` | `"127.0.0.1:8080"` | Address for the web interface and anonymous Git clone |
| `ssh_addr` | `"127.0.0.1:2222"` | Address for SSH, the authenticated Git transport |
| `public_url` | empty | Canonical browser address; must be HTTPS to enable passkey login |
| `dev_login` | empty | Development only: sign loopback browser requests in as this account |
| `open_registration` | `false` | Let anyone create an account by registering a passkey; requires `public_url` to be HTTPS |
| `max_blob_bytes` | `104857600` (100 MiB) | Largest single file accepted in a push |
| `receive_max_bytes` | `1073741824` (1 GiB) | Largest whole push Vole will accept |
| `lfs_object_max_bytes` | `2147483648` (2 GiB) | Largest single LFS object |
| `lfs_warn_bytes` | `5242880` (5 MiB) | Warn when a large binary is committed outside LFS; `0` turns the warning off |
| `lease_seconds` | `60` | How long a runner may hold a job without checking in before it is given to someone else |
| `max_jobs_per_repo` | `0` | How many jobs one repository may run at once; `0` means no limit |
| `pages_domain` | empty | Domain suffix for websites, as in `<repo>.<pages_domain>`; empty disables sites |
| `pages_ref` | `"pages"` | Branch served as a website |
| `pages_procs` | `4` | Number of Git reader processes per active site |
| `pages_cache_bytes` | `33554432` (32 MiB) | Memory used to cache site files |

The two push limits work at different levels. `max_blob_bytes` checks each file in
a push. `receive_max_bytes` caps the size of the whole push and is enforced by Git
while it receives the data, before any branch is updated.

## Public URL

Set `public_url` when people reach Vole through a different address than
`http_addr`, for example through a proxy:

```toml
public_url = "https://forge.example.com"
```

The CLI uses this to print a link to an issue, comment, or release it just
created. It is also the WebAuthn relying-party origin: browser login is enabled
only when `public_url` is an `https://` URL. Vole does not change how it routes
requests based on this setting.

## Open registration

By default only an administrator can create an account. Set
`open_registration = true` to let anyone create one by registering a passkey:

```toml
public_url = "https://forge.example.com"
open_registration = true
```

The setting has no effect unless `public_url` is HTTPS. New accounts start with
no repository-specific access: each repository's default role still applies. An
open-source project that wants outside contributions can publish the repository
and set its default role to `contributor`:

```sh
vole admin acl default demo contributor
```

A registered account can add its own SSH key from **Account**, so it can push to
the contributor namespace without an administrator. There is no email
verification; registration is a deliberate policy choice, not a safe default.

## Development login

Browsers require HTTPS for passkeys, which makes a local `http://127.0.0.1:8080`
preview awkward to use for write testing. `dev_login` is an explicit escape hatch:

```toml
http_addr = "127.0.0.1:8080"
dev_login = "you"
```

When set, a request from loopback is signed in as that account using a normal
server-side session. Vole refuses to start if `http_addr` is not a loopback
address, and logs a warning when the setting is active. The session cookie is
deliberately not named `__Host-` so a browser will store it over plain HTTP.
Never enable this on an instance other people can reach.

Logging out opts the browser out of automatic dev login; visit `/dev/login` to
sign back in. Remove `dev_login` and restart to turn it off entirely.

## Running behind a proxy

Vole serves plain HTTP. If the instance is public, terminate TLS in a proxy in
front of `http_addr`. Keep the `Host` header intact: Vole uses it to decide which
site a request belongs to.

```nginx
server {
  listen 443 ssl;
  server_name *.forge.example.com;
  location / {
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_pass http://127.0.0.1:8080;
  }
}
```

SSH is separate. Expose `ssh_addr` directly, or through a TCP proxy that keeps the
connection intact.

## What Vole stores

| Path | What it is |
|---|---|
| `data/users.db` | Accounts, names, SSH keys, passkeys, enrollment invites, browser sessions, instance admins, access rules, and locks. This is the main user database. Session and invite tokens are stored only as hashes. |
| `data/repos/` | Your Git repositories. |
| `data/index.db` | A rebuildable search index. |
| `data/runs.db` | The CI queue, finished-run index, and contributor-branch CI approvals. Partly rebuildable; deleting it loses pending work and approvals. |
| `data/lfs/` | Stored large files, CI logs, and build artifacts. |
| `data/audit.log` | A record of privileged actions. |
| `data/ssh_host_ed25519_key` | The SSH host key. It is Vole's only long-term stored secret; browser credentials are public keys and session tokens are hashed. |

See [Operations](operations.md) for backup and recovery.
