# Deploy a server

Deploy Vole on one Ubuntu 24.04 or Debian 13 machine. The cloud-init procedure
installs the package, writes the public configuration, creates the first instance
admin, and starts the service. Use the
[existing-machine procedure](#use-an-existing-machine) when the server is already
running.

## What you need

- A DNS name such as `forge.example.com` that you can point at the server.
- The SSH public key for the first instance admin.
- The release `.deb` URL for the server's architecture. Find it on the
  [Vole release page](https://rodent.software/vole/releases).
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
VOLE_PACKAGE_URL=https://rodent.software/vole/releases/v0.2.0/artifacts/vole_0.2.0-1_amd64.deb \
  ./render.sh > user-data.yaml
```

Inspect `user-data.yaml` before giving it to a provider. It contains the public
SSH key, package URL, and complete first-boot configuration.

| Variable | Default | Purpose |
|---|---|---|
| `HOSTNAME` | required | DNS name used for `public_url` and passkeys |
| `ADMIN_ACCOUNT` | required | Permanent name of the first instance admin |
| `ADMIN_SSH_KEY` | required | That account's public key |
| `VOLE_PACKAGE_URL` | required | Debian package for the server architecture |
| `ADMIN_EMAIL` | empty | Contact address for the certificate authority |
| `INSTANCE_NAME` | `Vole` | Display name for this forge |
| `TLS_MODE` | `acme` | `acme` manages certificates; `proxy` serves loopback HTTP for your TLS proxy |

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
| Inbound | 22 | Your administrators | Shell access |
| Inbound | 2222 | People who push | Vole Git over SSH |
| Inbound | 80 | Anywhere | ACME challenge and HTTPS redirect |
| Inbound | 443 | Anywhere | Forge over HTTPS |
| Outbound | any | Package and certificate providers | Installation and renewal |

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

Open the link in a private browser window and register a passkey. Then create and
clone a repository:

```sh
vole admin --remote ssh://git@forge.example.com:2222 \
  repo create demo --owner admin
vole admin --remote ssh://git@forge.example.com:2222 \
  acl set-default-role demo read
git clone ssh://git@forge.example.com:2222/demo.git
```

Omit `set-default-role` if `demo` should remain private.

## Use an existing machine

Install the package on the server:

```sh
curl -fsSLO https://rodent.software/vole/releases/v0.2.0/artifacts/vole_0.2.0-1_amd64.deb
sudo apt install ./vole_0.2.0-1_amd64.deb
```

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

## Troubleshoot

| Symptom | Check |
|---|---|
| Every connection times out | Public address, provider firewall, and security-group rules |
| Certificate warning or failure | `dig +short forge.example.com`, ports 80 and 443, and `journalctl -u vole` for ACME errors |
| First boot did not configure Vole | `/var/log/vole-first-boot.log`, package URL, and package architecture |
| Git cannot connect on 2222 | Inbound port 2222 and the SSH service listener |
| Push is refused | `vole whoami --remote ssh://git@forge.example.com:2222` and the public key rendered into user data |

Editing user data after creation does not rerun cloud-init. Change
`/etc/vole/vole.toml` and restart Vole for configuration updates:

```sh
sudo -e /etc/vole/vole.toml
sudo systemctl restart vole
```

## Next

- [Back up an instance](../operations.md#back-up-an-instance) — provider
  snapshots do not replace an application backup and restore test.
- [Set up a CI runner](runner.md) — run repository code on a separate machine.
- [Packages and upgrades](../packaging.md#upgrading) — install later releases
  after taking a backup.
