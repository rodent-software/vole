# Deploy on Linux

Set up a public forge on a dedicated Linux machine. You need `sudo` access, a
DNS name such as `forge.example.com`, and the SSH public key for the first
instance administrator. Open ports 22, 80, and 443 as described below, and
point the DNS name at the machine before starting Vole.

The service examples use systemd. Package installation supports Debian, Ubuntu,
Fedora, RHEL, Rocky, AlmaLinux, and Arch Linux; the runner setup below is
specific to Debian and Ubuntu.

## Install the package

Install Vole with the [Debian or Ubuntu package repository](../install.md#debian-or-ubuntu), the [Fedora, RHEL, or Rocky repository](../install.md#fedora-rhel-or-rocky), or the [Arch Linux repository](../install.md#arch-linux). The package installs the binary, systemd units, and `/etc/vole/vole.toml`; it does not create an instance admin or enable the service.

## What the package installs

| Path | Purpose |
|---|---|
| `/usr/bin/vole` | Vole binary with the release version embedded |
| `/usr/lib/systemd/system/vole.service` | Hardened forge service |
| `/usr/lib/systemd/system/vole-ssh-setup.service` | Boot helper that resolves `ssh_listen = "auto"` before the forge starts |
| `/usr/lib/systemd/system/vole-runner.service` | Runner service, disabled until configured |
| `/etc/vole/vole.toml` | Forge configuration, preserved as a conffile or Arch backup entry |
| `/etc/vole/runner.env` | Runner arguments, preserved as a conffile or Arch backup entry |
| `/usr/share/vole/sshd/vole.conf` | sshd drop-in for a hand-configured front door; the automatic helper renders `/etc/ssh/vole.conf` |
| `/usr/lib/vole/ssh-shell` | Login shell of the `git` account: runs one command, refuses the rest |
| `/usr/lib/tmpfiles.d/vole.conf` | Creates `/run/vole` as `vole:git` mode `2770` at boot |
| `/usr/share/doc/vole/` | `LICENSE` and `NOTICE` |
| `/var/lib/vole/data` | Repositories, databases, objects, logs, secrets, and host key |

The packages depend on Git and nothing else. A runner additionally needs Paca and
Paca's Linux guest assets; the package does not install them because a server-only
install has no use for a hypervisor. SQLite is compiled into the binary
by a pure-Go driver, so the executable is static and no package names a runtime
database library. That is also what lets the release publish one Linux binary
and two macOS binaries that run without a matching system SQLite; see
[Install a release binary](../install.md#install-a-release-binary) and
[Install on macOS](../install.md#install-on-macos).

Installation creates the `vole` service account, creates a `git` account for the
SSH front door, and initializes the data directory. It does not create an
instance admin, enable the forge service, or touch `/etc/ssh`. On the first start
the shipped `vole-ssh-setup.service` runs `vole ssh-setup --config
/etc/vole/vole.toml` as root: for the packaged `ssh_listen = "auto"` it uses the
system sshd on port 22 when sshd is available, otherwise binds port 22 directly
when free, and falls back to 2222. An existing `ssh_listen` or `ssh_addr` in your
configuration is left alone.

Run local administration as the service user so new files retain the correct
ownership:

```sh
sudo -u vole vole admin --config /etc/vole/vole.toml account list
```


## Configure the service

The package config already asks for `ssh_listen = "auto"`. Set the web and TLS
settings in `/etc/vole/vole.toml`:

```toml
data_dir = "/var/lib/vole/data"
http_addr  = ":80"
https_addr = ":443"
public_url = "https://forge.example.com"
acme_email = "you@example.com"
ssh_listen = "auto"
```

The package grants `CAP_NET_BIND_SERVICE` to `vole.service`, which is enough for
ports 80 and 443 and for Vole's direct listener on 22 when sshd is absent. The
service still runs as the unprivileged `vole` account.

If another service terminates TLS, leave `https_addr` empty, use
`http_addr = "127.0.0.1:8080"`, and follow
[Running behind a proxy](../configuration.md#running-behind-a-proxy).

To choose an SSH mode yourself, set `ssh_listen = "tcp"`, `"socket"`, or
`"none"`, or set `ssh_addr` to pin the direct listener; `auto` then steps aside.
For example, `ssh_listen = "tcp"` with `ssh_addr = "0.0.0.0:2222"` keeps the old
behavior exactly.

## Service sandbox

The forge unit keeps only `CAP_NET_BIND_SERVICE` (for SSH on 22 and automatic
HTTPS on 80/443), sets `UMask=0027`, provides private temporary and device trees,
hides other processes, and makes `/var/lib/vole` its only writable path. The front
door adds one exception, `/run/vole`, for the socket `sshd`'s forced command
connects to. `MemoryDenyWriteExecute=true` is appropriate because the forge runs
no JIT.

The separate root `vole-ssh-setup.service` runs only at start, before
`vole.service`, and resolves `ssh_listen = "auto"`. It writes the runtime decision
beside the socket and, when sshd is the front door, validates and reloads sshd.
An explicit `ssh_listen` or `ssh_addr` makes it a no-op. Do not run the forge as
root or relax its unit for CI; the runner has a separate unit and security model.

## Open the firewall

The package does not change firewall rules. Open SSH and HTTP/HTTPS in the host
firewall or provider security group. With the automatic sshd front door, inbound
22 is the only SSH port. Open 2222 only when port 22 is unavailable and Vole
falls back to its own listener there (or when you configured it explicitly).

```sh
# ufw
sudo ufw allow 22/tcp
sudo ufw allow 80/tcp
sudo ufw allow 443/tcp
sudo ufw allow 2222/tcp   # only when Vole falls back to its own listener
```

Or, on a firewalld host:

```sh
sudo firewall-cmd --permanent --add-service=ssh
sudo firewall-cmd --permanent --add-service=http
sudo firewall-cmd --permanent --add-service=https
sudo firewall-cmd --permanent --add-port=2222/tcp   # only for the fallback listener
sudo firewall-cmd --reload
```

## Create the first admin

Copy your public key to the server, then create the admin and start Vole:

```sh
sudo -u vole vole admin --config /etc/vole/vole.toml \
  account create admin --key /tmp/your-key.pub --role admin
sudo systemctl enable --now vole
```

Open `https://forge.example.com`. The first request can take a few seconds while
Vole obtains its certificate. Issue the admin's one-time passkey enrollment link
from your computer:

```sh
vole admin --remote ssh://git@forge.example.com account invite admin
```

The automatic setup uses sshd on port 22, so the remote has no port. If port 22
is unavailable and Vole fell back to 2222, use
`ssh://git@forge.example.com:2222`; `journalctl -u vole-ssh-setup` prints which
endpoint was chosen. Open the link in a private browser window and register a
passkey.

## Verify

Create and clone a repository from your computer:

```sh
vole admin --remote ssh://git@forge.example.com repo create demo
vole admin --remote ssh://git@forge.example.com \
  acl set-default-role demo reader
git clone ssh://git@forge.example.com/demo.git
```

Omit `set-default-role` if `demo` should remain private. With the `:2222` fallback,
keep the port in all three commands.

## Put sshd in front of Vole (optional) {: #put-sshd-in-front-of-vole }

The packaged `ssh_listen = "auto"` does this for you on boot when sshd is
available. This section explains how it works and how to configure it by hand.

Vole's own SSH listener answers on 2222 unless it can use 22, so every clone URL
carries the port. Letting the system sshd authenticate and hand the session to
Vole removes the port and keeps one SSH endpoint on the host.

The system sshd can do the authentication and keep Vole behind it:

```
client --ssh:22--> system sshd
                     | AuthorizedKeysCommand -> vole ssh-authorized-keys
                     | forced command        -> vole ssh-exec --session <token>
                     v
              vole ssh-exec (the git account; no data access)
                     | one framed request over a local socket
                     v
              vole serve (the only writer)
```

A key is still a Vole account; sshd asks `vole ssh-authorized-keys` whether it is,
and the forced command it runs hands the session to the running service over
`/run/vole/ssh.sock`. Because sshd owns 22, `ssh_addr = "0.0.0.0:22"` puts no port
in any URL, and `git clone ssh://git@forge.example.com/demo.git` works.

### Automatic setup

On a fresh package install, `/etc/vole/vole.toml` has `ssh_listen = "auto"`.
When Vole starts, `vole-ssh-setup.service` runs before it and:

1. If sshd is active on the host and the `ssh_user` account has
   `/usr/lib/vole/ssh-shell`, renders `/etc/ssh/vole.conf`, appends its `Include`
   at the **end** of `/etc/ssh/sshd_config` if it is not already there, checks
   with `sshd -t`, and reloads sshd. The include must be last because a `Match`
   block applies to everything after it.
2. Otherwise, if port 22 is free, tells Vole to bind port 22 directly.
3. Otherwise, falls back to Vole's own listener on port 2222, and logs that
   choice in `journalctl -u vole-ssh-setup`.

The decision is written to `/run/vole/ssh-auto.toml`, beside the socket; your
`vole.toml` is not rewritten. Next boot resolves again, so installing or
removing sshd is picked up. If sshd is active without a usable `git` account or
rejects the drop-in, the helper leaves sshd untouched and falls back.

To configure the front door by hand without auto, render the drop-in with
`vole ssh-config --destination /etc/ssh/vole.conf > vole.conf` (or copy the
shipped `/usr/share/vole/sshd/vole.conf` and include that path) and follow these
steps:

1. Read the drop-in. It names the `git` account the package created. If you set
   `ssh_user` to something else, change its `Match User` line to that account and
   give the account `/usr/lib/vole/ssh-shell` as its shell.

2. Append one line at the **end** of `/etc/ssh/sshd_config`:

   ```
   Include /etc/ssh/vole.conf
   ```

   **It must be last.** A `Match` block applies to everything after it, so an
   include placed above other settings would silently scope them to the `git`
   account.

   ```sh
   sudo install -m 0644 vole.conf /etc/ssh/vole.conf
   echo 'Include /etc/ssh/vole.conf' | sudo tee -a /etc/ssh/sshd_config
   sudo sshd -t && sudo systemctl reload ssh    # on RHEL the unit is sshd
   ```

3. Set the three settings in `/etc/vole/vole.toml`:

   ```toml
   ssh_listen = "socket"
   ssh_addr = "0.0.0.0:22"
   ssh_public_host_key_file = "/etc/ssh/ssh_host_ed25519_key.pub"
   ```

   `ssh_addr` is now only what generated clone URLs say; Vole binds no TCP port
   of its own. `ssh_socket` defaults to `/run/vole/ssh.sock`, which is the path
   the package creates for it.

4. Restart Vole:

   ```sh
   sudo systemctl restart vole
   ```

Then check the three answers that matter:

```sh
ssh git@forge.example.com          # refused: this account runs no shell
vole whoami --remote ssh://git@forge.example.com/demo.git
git clone ssh://git@forge.example.com/demo.git
```

### Migrate an existing instance

An existing `/etc/vole/vole.toml` is preserved as a conffile. Nothing changes
until you opt in: replacing `ssh_addr = "0.0.0.0:2222"` with
`ssh_listen = "auto"` (and removing the explicit `ssh_addr`) lets the next boot
choose port 22; keeping `ssh_listen = "tcp"` behaves exactly as before, on 2222.

- For a live switch to auto, edit `/etc/vole/vole.toml` and run
  `sudo systemctl restart vole`; the setup unit runs before the forge.
- Clients need a new `known_hosts` entry for the host on 22. The old
  `[host]:2222` entry becomes unused and does no harm:
  `ssh-keyscan forge.example.com >> ~/.ssh/known_hosts`.
- Remotes drop the port:
  `git remote set-url origin ssh://git@forge.example.com/demo.git`. A remote
  still naming `:2222` keeps working only while the built-in listener is up, so
  change the remotes before you switch.
- Runners: replace `--remote ssh://git@host:2222` with
  `--remote ssh://git@host`, and re-pin `runner_known_hosts` with `ssh-keyscan
  host` (no `-p`). The packaged runner template renders both shapes with
  `SSH_PORT`. A runner that keeps `:2222` fails its first lease with a
  connection error, not an authentication error.
- CI jobs that act as a bot change nothing: the host key they verify comes from
  the lease, and in this mode that is sshd's key.
- Backups change: `/etc/ssh/ssh_host_ed25519_key` is now part of what must
  survive a restore, and `data/ssh_host_ed25519_key` is only used by direct mode.

To go back from auto or from the sshd front door, set `ssh_listen = "tcp"` and
`ssh_addr` to the built-in listener's address, remove the `Include` line (or
`/etc/ssh/vole.conf`), run `sshd -t` and reload the SSH service (`ssh` on Debian
and Ubuntu, `sshd` on RHEL), restart Vole, and put `:2222` back in the remotes
and runner arguments.

## Set up a runner on Linux

Install Vole, Paca, and the runner in one step with the bootstrap script:

```sh
curl -fsSL https://rodent.software/vole/channels/stable/runner-install.sh \
  | sudo sh -s -- \
      --remote ssh://git@forge.example.com \
      --repo vole --repo paca \
      --jobs 2 --network bridge --memory 4G --cpus 2
```

With the default sshd front door the remote has no port; if the forge fell back
to Vole's own listener, use `--remote ssh://git@forge.example.com:2222` instead.
Add `--guest linux/amd64` to restrict the
guests the machine advertises, `--label gpu` for a pool label, or `--version
v0.2.0` to pin both packages and guest assets. The script installs Vole and
Paca from their release channels, installs `virtiofsd` when it is missing,
downloads Paca's Linux guest assets, creates the `ci-runner` account and its SSH
key in `/var/lib/vole-runner`, adds the account to `kvm`, pins the forge's host
key in `/etc/vole/runner_known_hosts`, writes `/etc/vole/runner.env`, and
enables and starts `vole-runner.service`.

Inspect the plan first with `--dry-run`; after installation, run the script with
`--check` to verify the binaries, assets, KVM access, key, host-key pin, and
service state. The script prints the public key and the `vole admin` commands to
register the bot account and grant the `runner` role on each repository.

The forge host key is scanned once and trusted from then on. Confirm its
fingerprint through a trusted channel before relying on it in production. Remove
`/etc/vole/runner_known_hosts` and rerun the script (or pass `--force-host-key`)
to re-pin it.

`systemctl status vole-runner` and `journalctl -u vole-runner` report Paca probe,
asset, and connection failures. Register and authorize the runner under
[Runners](../runner.md#register-and-authorize-the-runner).

## Troubleshooting

Start with the service journal and the port that the clone URL names. These are
the failures that happen before the forge is reachable.

| Symptom | Check |
|---|---|
| Every connection times out | Public address, provider firewall, and security-group rules |
| Certificate warning or failure | `dig +short forge.example.com`, ports 80 and 443, and `journalctl -u vole` for ACME errors |
| First boot did not configure Vole | `/var/log/vole-first-boot.log`, package URL, and package architecture |
| Git cannot connect | `journalctl -u vole-ssh-setup` for the chosen port; inbound 22 for the front door, or 2222 for the fallback |
| `ssh git@forge.example.com` says "this account runs no shell" | Correct: the front-door account runs only the forced command |
| Push is refused with `Permission denied (publickey)` | `journalctl -u sshd` for `AuthorizedKeysCommand` errors, `vole whoami`, and the key rendered into user data |
| Push fails but fetch works | The remote still names `:2222` while the built-in listener is off |
| A clone verifies the wrong host key | A stale `[host]:2222` entry in `known_hosts`; the front door's entry is plain `host` |

## Next

- [Cloud-init](cloud-init.md) — bootstrap a VPS or cloud instance on first boot.
- [Runners](../runner.md) — register and verify the runner.
- [Configuration](../configuration.md) — the full `vole.toml` surface.
