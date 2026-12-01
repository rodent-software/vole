# Deploy a server

Deploy Vole on one Ubuntu 24.04 or Debian 13 machine. For Windows, see
[Deploy on Windows](windows.md); for a Mac, see [Deploy on macOS](macos.md). The cloud-init procedure
installs the package, writes the public configuration, creates the first instance
admin, and starts the service. Use the
[existing-machine procedure](#use-an-existing-machine) when the server is already
running.

## What you need

- A DNS name such as `forge.example.com` that you can point at the server.
- The SSH public key for the first instance admin.
- The release `.deb` URL for the server's architecture. Copy it from the
  [current stable release](https://rodent.software/vole/channels/stable).
- A Vole source checkout and an [installed Vole binary](../install.md) on your
  computer for rendering and remote administration.
- `envsubst`, provided by `gettext-base` on Debian and Ubuntu or `gettext`
  elsewhere.

Account names are permanent. Choose the admin name before rendering the file.

## 1. Render the first-boot file

From the source checkout:

```sh
cd deploy/cloud-init

HOSTNAME=forge.example.com \
ADMIN_ACCOUNT=admin \
ADMIN_EMAIL=you@example.com \
ADMIN_SSH_KEY="$(cat ~/.ssh/id_ed25519.pub)" \
SSH_PORT=22 \
VOLE_PACKAGE_URL=https://rodent.software/vole/releases/v0.2.0/artifacts/vole_0.2.0-1_amd64.deb \
  ./render.sh > user-data.yaml
```

`SSH_PORT=22` puts the system sshd in front of Vole, which is what makes every
clone URL portless. Omit it to use Vole's own listener on 2222 instead; the rest
of this page works either way, and
[Put sshd in front of Vole](#put-sshd-in-front-of-vole) says what changes.

Inspect `user-data.yaml` before giving it to a provider. It contains the public
SSH key, package URL, and complete first-boot configuration.

| Variable | Default | Purpose |
|---|---|---|
| `HOSTNAME` | required | DNS name used for `public_url` and passkeys |
| `ADMIN_ACCOUNT` | required | Permanent name of the first instance admin |
| `ADMIN_SSH_KEY` | required | That account's public key |
| `VOLE_PACKAGE_URL` | required | Debian package URL from the [current stable release](https://rodent.software/vole/channels/stable) |
| `ADMIN_EMAIL` | empty | Contact address for the certificate authority |
| `INSTANCE_NAME` | `Vole` | Display name for this forge |
| `TLS_MODE` | `acme` | `acme` manages certificates; `proxy` serves loopback HTTP for your TLS proxy |
| `SSH_PORT` | `2222` | `22` lets the system sshd authenticate and drops the port from clone URLs; anything else is Vole's own listener |

For `TLS_MODE=proxy`, configure the proxy and client-IP header as described in
[Running behind a proxy](../configuration.md#running-behind-a-proxy).

## 2. Create the machine

A small team can start with 2 vCPU, 4 GB of memory, and 40 GB of disk. Increase
disk for large repositories, LFS objects, and CI artifacts. Give the server a
public IPv4 address and enable provider backups.

Paste `user-data.yaml` into the provider's user-data field:

| Provider | Suggested image and size | User-data location |
|---|---|---|
| Hetzner Cloud | Ubuntu 24.04, CX22 | **Add Server → Cloud config** |
| DigitalOcean | Ubuntu 24.04 LTS x64, Basic 2 vCPU / 4 GB | **Create Droplet → Advanced options → User data** |
| AWS | Canonical Ubuntu 24.04 LTS, `t3.medium`, 40 GiB encrypted gp3 | **Launch instance → Advanced details → User data** |

On AWS, use a public subnet with auto-assigned public IPv4. Debian 13 is also
supported on Hetzner and DigitalOcean. Provider names and console layouts can
change; the requirement is an Ubuntu or Debian machine that accepts cloud-init
user data.

## 3. Open the required ports

| Direction | TCP port | Allowed source | Purpose |
|---|---:|---|---|
| Inbound | 22 | Your administrators | Shell access, and Git over SSH when sshd is the front door |
| Inbound | 2222 | People who push | Vole Git over SSH when Vole's own listener serves it |
| Inbound | 80 | Anywhere | ACME challenge and HTTPS redirect |
| Inbound | 443 | Anywhere | Forge over HTTPS |
| Outbound | any | Package and certificate providers | Installation and renewal |

With `SSH_PORT=22` there is no inbound 2222 to open: sshd already answers on 22,
and Vole is reached only through it and over the local socket. Keep 2222 closed
unless you also run the built-in listener.

Use the provider firewall or AWS security group. Hetzner and DigitalOcean servers
can be open until a firewall is attached; AWS instances normally require inbound
rules. For `TLS_MODE=proxy`, expose only the ports your arrangement needs and
keep Vole's HTTP listener on loopback.

## 4. Point DNS at the server

Create an `A` record for `forge.example.com` with the machine's public IPv4
address. Vole cannot obtain a certificate until this name resolves to the server.

Cloud-init runs only on first boot. Setup output is written to
`/var/log/vole-first-boot.log`; service output is available with
`journalctl -u vole`.

## 5. Verify and enroll the admin

Open `https://forge.example.com`. The first request can take a few seconds while
Vole obtains its certificate.

From your computer, issue the admin's one-time passkey enrollment link:

```sh
vole admin --remote ssh://git@forge.example.com:2222 account invite admin
```

With `SSH_PORT=22` the remote is `ssh://git@forge.example.com` — no port. The
examples below keep `:2222` for the built-in listener; drop it for the front
door.

Open the link in a private browser window and register a passkey. Then create and
clone a repository:

```sh
vole admin --remote ssh://git@forge.example.com:2222 \
  repo create demo
vole admin --remote ssh://git@forge.example.com:2222 \
  acl set-default-role demo read
git clone ssh://git@forge.example.com:2222/demo.git
```

Omit `set-default-role` if `demo` should remain private.

## Use an existing machine

Install Vole with the
[Debian or Ubuntu package repository](../install.md#debian-or-ubuntu), then
return here to configure the server.

Write `/etc/vole/vole.toml`:

```toml
data_dir = "/var/lib/vole/data"
http_addr  = ":80"
https_addr = ":443"
public_url = "https://forge.example.com"
acme_email = "you@example.com"
ssh_addr = "0.0.0.0:2222"
```

The hardened unit needs one capability to bind ports 80 and 443:

```sh
sudo install -d -m 0755 /etc/systemd/system/vole.service.d
sudo tee /etc/systemd/system/vole.service.d/bind.conf >/dev/null <<'EOF'
[Service]
CapabilityBoundingSet=CAP_NET_BIND_SERVICE
AmbientCapabilities=CAP_NET_BIND_SERVICE
EOF
sudo systemctl daemon-reload
```

Copy your public key to the server, then create the admin and start Vole:

```sh
sudo -u vole vole admin --config /etc/vole/vole.toml \
  account create admin --key /tmp/your-key.pub --role admin
sudo systemctl enable --now vole
```

Return to [Point DNS at the server](#4-point-dns-at-the-server) and continue.
For a proxy setup, leave `https_addr` empty, use
`http_addr = "127.0.0.1:8080"`, and follow
[Running behind a proxy](../configuration.md#running-behind-a-proxy).

## Put sshd in front of Vole

Vole's own SSH listener answers on 2222 so it does not fight sshd, and every clone
URL then carries `:2222`. The other arrangement is to let the system sshd do the
authentication and keep Vole behind it:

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

Nothing else about the instance moves: `vole serve` is still the only writer, and
Vole's own listener stays the default for development.

### A fresh cloud-init instance

`SSH_PORT=22` renders the front-door configuration, adds `ssh_listen = "socket"`,
and appends the sshd include on first boot:

```sh
SSH_PORT=22 ./render.sh > user-data.yaml
```

### An existing instance

The package creates the `git` account and ships the drop-in at
`/usr/share/vole/sshd/vole.conf`; it does not install it, and it never edits
`/etc/ssh`. Four steps, in this order:

1. Read the drop-in. It names the `git` account the package created. If you set
   `ssh_user` to something else, change its `Match User` line to that account and
   give the account `/usr/lib/vole/ssh-shell` as its shell.

2. Append one line at the **end** of `/etc/ssh/sshd_config`:

   ```
   Include /usr/share/vole/sshd/vole.conf
   ```

   It must be last. A `Match` block applies to everything after it, so an include
   placed above other settings would silently scope them to the `git` account.

   ```sh
   echo 'Include /usr/share/vole/sshd/vole.conf' | sudo tee -a /etc/ssh/sshd_config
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

### On macOS

A full macOS deployment — service variants, paths, the service account, and the
launchd caveats — lives on [Deploy Vole on macOS](macos.md). This section is only
the sshd front door. The `Match` block is the same; everything around it is not.
The release still attaches `vole-darwin-sshd.conf`, but `vole ssh-config` renders
the drop-in with the real binary and config paths, which is what a Homebrew
install needs:

```sh
vole ssh-config --platform darwin > /etc/ssh/vole.conf
```

Render it before you install it. The header it prints carries the macOS steps;
the `--vole`, `--config`, and `--socket` flags replace the defaults it names.

1. Enable Remote Login and append one line at the **end** of `/etc/ssh/sshd_config`:

   ```sh
   sudo systemsetup -setremotelogin on
   echo 'Include /etc/ssh/vole.conf' | sudo tee -a /etc/ssh/sshd_config
   ```

2. Check and reload sshd:

   ```sh
   sudo sshd -t && sudo launchctl kickstart -k system/com.openssh.sshd
   ```

3. Install the shell wrapper and create the forced-command account. The account's
   login shell has to exec exactly one thing, so a three-line wrapper hands off to
   `vole ssh-shell`. Put it where the drop-in names it, pointing at your prefix
   (`/usr/local` for a system install, `/opt/homebrew` for Homebrew on Apple
   Silicon):

   ```sh
   sudo mkdir -p /usr/local/lib/vole
   printf '#!/bin/sh\nexec /usr/local/bin/vole ssh-shell "$@"\n' | sudo tee /usr/local/lib/vole/ssh-shell
   sudo chmod 0755 /usr/local/lib/vole/ssh-shell
   sudo sysadminctl -addUser git -fullName "Vole git" -shell /usr/local/lib/vole/ssh-shell
   ```

   Then set the three settings in `vole.toml` and put `ssh_socket` where both
   accounts can reach it.

4. Decide the socket directory's group. macOS has no `/run` or tmpfiles, so the
   operator creates the shared directory. Use one shared group: create it, put
   the service account (`_vole`) and `git` in it, and make the directory
   `_vole:git` with setgid so the socket inherits the group:

   ```sh
   sudo dseditgroup -o create -r "Vole front door" vole
   sudo dseditgroup -o edit -a _vole -t user vole
   sudo dseditgroup -o edit -a git -t user vole
   sudo mkdir -p /usr/local/var/vole
   sudo chown _vole:git /usr/local/var/vole
   sudo chmod 2770 /usr/local/var/vole
   ```

   `ssh_socket` then names `/usr/local/var/vole/ssh.sock`, and the socket's `0660`
   is reachable by both because setgid carries the shared group onto it. A single
   shared group is the simple answer; a `vole`/`git` pair adds nothing here
   because only these two accounts ever touch the socket.

5. Restart Vole the way you started it.

`AuthorizedKeysCommandUser` is the account `vole serve` runs as. Start the
service with the LaunchAgent or LaunchDaemon in
[Deploy Vole on macOS](macos.md).

`vole whoami` returning your account name means sshd resolved your key to it and
the forced command reached the service.

The port disappears from every remote the same way, because they all use the same
SSH endpoint. A command that acts on a repository names it in the URL;
`vole admin` and `vole runner` name only the instance:

```sh
vole whoami --role --remote ssh://forge.example.com/demo.git
vole secret list demo --remote ssh://forge.example.com/demo.git
vole change show 42 --remote ssh://forge.example.com/demo.git
vole run list --remote ssh://forge.example.com/demo.git
vole admin --remote ssh://forge.example.com account invite admin
vole runner --remote ssh://forge.example.com
```

Inside a clone, `--remote origin` is the shorter form of the repository ones.

A `:2222` in an example elsewhere on this site belongs to Vole's own listener;
drop it for an instance whose sshd is the front door.

### Migrate an existing instance

- Nothing changes until you opt in. An instance that keeps `ssh_listen = "tcp"`
  behaves exactly as before, on 2222.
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

To go back, reverse the four steps: set `ssh_listen = "tcp"` and `ssh_addr` to the
built-in listener's address, remove the `Include` line, `sshd -t`, reload the SSH
service (`ssh` on Debian and Ubuntu, `sshd` on RHEL), restart Vole, and put
`:2222` back in the remotes and runner arguments.

## Troubleshoot

| Symptom | Check |
|---|---|
| Every connection times out | Public address, provider firewall, and security-group rules |
| Certificate warning or failure | `dig +short forge.example.com`, ports 80 and 443, and `journalctl -u vole` for ACME errors |
| First boot did not configure Vole | `/var/log/vole-first-boot.log`, package URL, and package architecture |
| Git cannot connect on 2222 | Inbound port 2222 and `ssh_listen`; with the front door there is no 2222 |
| `ssh git@forge.example.com` says "this account runs no shell" | Correct: the front-door account runs only the forced command |
| Push is refused with `Permission denied (publickey)` | `journalctl -u sshd` for `AuthorizedKeysCommand` errors, `vole whoami`, and the key rendered into user data |
| Push fails but fetch works | The remote still names `:2222` while the built-in listener is off |
| A clone verifies the wrong host key | A stale `[host]:2222` entry in `known_hosts`; the front door's entry is plain `host` |

Editing user data after creation does not rerun cloud-init. Change
`/etc/vole/vole.toml` and restart Vole for configuration updates:

```sh
sudo -e /etc/vole/vole.toml
sudo systemctl restart vole
```

## Next

- [Deploy Vole on macOS](macos.md) — the launchd service, paths, and service
  account on a Mac.
- [Back up an instance](../operations.md#back-up-an-instance) — provider
  snapshots do not replace an application backup and restore test.
- [Set up a CI runner](runner.md) — run repository code on a separate machine.
- [Packages and upgrades](../packaging.md#upgrading) — install later releases
  after taking a backup.
