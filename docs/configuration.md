# Configuration

Vole reads one TOML file at startup. The built-in defaults support a loopback
instance; configure a public URL and HTTPS before people use browser sign-in.
The Admin page's **Configuration** tab shows the effective values read-only.

Use this guide for common setups. The
[configuration reference](reference/configuration.md) lists every setting,
default, limit, and refused combination.

## Which config Vole reads

Local commands look for a configuration in this order:

1. `--config <path>`
2. the `VOLE_CONFIG` environment variable
3. `./vole.toml`
4. `~/.vole/vole.toml`

If no file exists, Vole uses its built-in defaults with `data_dir = "./data"`.
Initializing `~/.vole` therefore lets later commands find the instance from any
directory. For another location, run from that directory or name the file:

```sh
vole admin --config /srv/vole/vole.toml account list
export VOLE_CONFIG=/srv/vole/vole.toml
vole admin account list
```

Restart `vole serve` after editing the file.

## A minimal config

A local instance needs only paths and listeners:

```toml
data_dir = "./data"
http_addr = "127.0.0.1:8080"
ssh_addr = "127.0.0.1:2222"
# public_url = "https://forge.example.com"
```

`vole admin init --dir <directory>` writes a commented starter file. Keep the
listeners on loopback until you have chosen how to expose the service.

## SSH surface

`ssh_listen` decides what serves SSH.

- `"tcp"` (the default) is Vole's own listener on `ssh_addr`, and `ssh_addr` is
  also where generated clone URLs point.
- `"socket"` puts the system sshd in front: it authenticates the key and runs a
  forced command that reaches `vole serve` over `ssh_socket`, and this process
  binds no TCP port. The package ships the sshd drop-in at
  `/usr/share/vole/sshd/vole.conf` and does not install it;
  [Put sshd in front of Vole](deploy/index.md#put-sshd-in-front-of-vole) has the
  four steps. `ssh_addr` then only names the host and port clone URLs
  carry (sshd on 22 makes the port disappear), `ssh_user` names the account sshd
  runs, and `ssh_public_host_key_file` is sshd's public key, which a CI job
  verifies instead of Vole's own.
- `"none"` serves no SSH at all; pushes would have nowhere to go, but the web and
  anonymous clone over HTTP keep working.

The `socket` mode expects sshd to run `vole ssh-authorized-keys` for a dedicated
`git` account whose shell is `vole ssh-shell`. The package creates that account
and ships the sshd configuration; it does not install it, because editing
somebody's sshd is their decision. If the machine already has a `git` account, the
package leaves it alone and you set `ssh_user` to an account you create.

## Public URL

Set `public_url` to the canonical browser origin:

```toml
public_url = "https://forge.example.com"
```

Vole uses this origin for passkeys, generated issue and release links, clone
URLs, LFS downloads, and Go module import prefixes. Browser sign-in is enabled
only when this is an HTTPS URL. The SSH clone host also comes from this name;
its port comes from `ssh_addr`.

Do not add a path, query, fragment, or user information. Set `public_url` on
every non-loopback instance so generated links do not depend on a request's
untrusted `Host` header.

## Automatic HTTPS with ACME

Vole can obtain and renew certificates without a separate proxy. Point DNS at
the server, make TCP ports 80 and 443 reachable, and set:

```toml
http_addr  = ":80"
https_addr = ":443"
public_url = "https://forge.example.com"
acme_email = "admin@example.com"
```

Setting `https_addr` enables ACME. The HTTPS listener serves the forge; the HTTP
listener answers HTTP-01 challenges and redirects everything else to HTTPS. Vole
also tries TLS-ALPN-01 on port 443. Certificates are obtained on first use and
renewed in the background.

By default, the certificate name comes from `public_url`. To serve multiple
names, list each one explicitly:

```toml
acme_domains = ["forge.example.com", "git.example.com"]
```

Wildcard certificates are not supported. ACME state, including the account key,
lives in `data/acme/` by default. Back it up with the instance.

While testing, avoid production certificate rate limits:

```toml
acme_directory_url = "https://acme-staging-v02.api.letsencrypt.org/directory"
```

Binding ports below 1024 requires `CAP_NET_BIND_SERVICE` in the packaged systemd
unit. See [Packages and upgrades](packaging.md#what-the-package-installs).

## Running behind a proxy

When a proxy terminates TLS, leave `https_addr` empty and keep Vole on loopback:

```toml
http_addr = "127.0.0.1:8080"
public_url = "https://forge.example.com"
git_http_client_ip_header = "X-Forwarded-For"
```

Preserve the original `Host` header so repository and site routing work:

```nginx
server {
  listen 443 ssl;
  server_name forge.example.com;
  location / {
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_pass http://127.0.0.1:8080;
  }
}
```

`git_http_client_ip_header` tells Vole which trusted-proxy header carries the
client address. Vole uses the last entry, appended by the nearest proxy, for
per-client read and sign-in limits. Leave the setting empty without a trusted
proxy; otherwise clients can supply the header themselves.

Expose `ssh_addr` directly or through a TCP proxy. HTTP proxy configuration does
not forward Git over SSH.

## Open registration

By default, only an instance admin creates accounts. To allow visitors to
register their own passkeys:

```toml
public_url = "https://forge.example.com"
open_registration = true
open_registration_role = "contributor"
```

Registration requires an HTTPS `public_url`. The instance-wide role applies only
to public repositories; `contributor` allows discussion and pushes to the
account's own contributor namespace. It does not grant access to private
repositories or shared branches. Vole refuses `runner`, `maintainer`, and `admin`
for self-registration.

Registration has no email verification. Leave it disabled unless the instance
intends to accept public accounts. See
[Accounts and access](accounts-and-access.md#browser-sign-in).

## Development sign-in

For a loopback-only development server, you can sign browser requests in without
a passkey:

```toml
http_addr = "127.0.0.1:8080"
dev_only = true
dev_login = "you"
```

Vole requires `dev_only`, a loopback HTTP listener, no HTTPS listener, and an
unset or loopback `public_url`. It rejects forwarded headers for this automatic
sign-in so a proxy cannot turn a remote request into a local one.

Signing out opts the browser out until you visit `/-/dev/login`. Remove
`dev_login` and restart to disable it. Never enable this on a shared instance.

For a development checkout, `DEVELOPMENT.md` provides a complete throwaway
instance procedure.

## Set resource limits

The defaults target a small team. Set repository quotas explicitly on a shared
instance; their default of `0` means no limit:

```toml
repo_max_refs = 500
repo_max_metadata_entries = 2000
repo_max_metadata_bytes = 33554432
repo_max_bytes = 5368709120
repo_max_lfs_bytes = 10737418240
```

Other settings bound individual files, whole pushes, anonymous reads, SSH
connections, runner leases, and site caches. The
[settings table](reference/configuration.md#settings) lists all defaults, and
[anonymous read limits](reference/configuration.md#anonymous-read-limits)
explains the HTTP transport controls.

## Customizing the instance

`instance_repo` names a repository whose files customize the landing page and
appearance:

```toml
instance_name = "Acme Forge"
instance_repo = "vole-instance"
```

`vole admin init` creates the default private customization repository. An
instance admin can also scaffold it from **Admin → Configuration**. Push these
paths to change it:

| Path | Purpose |
|---|---|
| `profile/README.md` | Public landing-page introduction |
| `profile/private/README.md` | Optional introduction for signed-in readers |
| `profile/custom.css` | Instance-wide style overrides |
| `profile/themes/<id>.css` | Selectable theme packs |
| `profile/favicon.svg` | Custom favicon |
| `assets/` | CSS, image, and font assets |

Set `instance_repo = ""` to disable customization. For theme syntax, design
tokens, file rules, and security boundaries, see
[Instance customization](reference/instance-customization.md).

## Refused configurations

`vole serve` reports invalid combinations before opening listeners. These include
unsafe development sign-in, registration without HTTPS, malformed public URLs,
invalid ACME settings, negative limits, and a whole-push limit below the
single-file limit. See the
[refused-configuration table](reference/configuration.md#refused-configurations).

## What Vole stores

`data_dir` contains repositories, account and CI databases, large files, logs,
indexes, secrets, and host keys. Some files are authoritative and others can be
rebuilt. [Instance data](reference/configuration.md#instance-data) is the storage
reference; [Back up an instance](operations.md#back-up-an-instance) turns it into
a procedure.

## Next

- [Deploy a server](deploy/index.md) — apply a public configuration on a new
  machine.
- [Accounts and access](accounts-and-access.md) — grant roles and credentials.
- [Operations](operations.md) — back up, restore, and monitor the instance.
