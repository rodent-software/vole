# Deploying Vole to a server

Vole is one binary, one configuration file, and one directory of state. It needs
no database server, no cache, and no object store, so "deploying" means: get one
small machine, install the package, say what address people will reach it on, and
start it.

This page does that for you. The machine configures itself on its first boot from
a file you paste into the provider's console — no Terraform, no API token, and
nothing to install on your own computer except the shell you already have. It
works the same on Hetzner Cloud, DigitalOcean, AWS, and any other provider that
accepts user data; only the form you paste into is different, and [the provider
differences](#create-the-machine) are one table.

If the machine already exists and you have shell access, skip to [a machine you
already have](#a-machine-you-already-have).

## What you need

- **A DNS name** you can point at the machine, such as `forge.example.com`.
  Vole puts this in `public_url`, and browsers bind a passkey to that address, so
  pick the name you intend to keep.
- **An SSH key.** It becomes the first account, and it is how you push. Any key
  you already use with another forge works.
- **A package file.** Vole's releases are published on its own instance, at
  [rodent.software/vole/releases](https://rodent.software/vole/releases). Open
  the release you want and copy the URL of the file for your machine's
  architecture: `…/vole/releases/<tag>/artifacts/vole_<version>-1_amd64.deb`, or
  `arm64` instead of `amd64`.

There is no container image. Vole is one process whose state is a directory on
local disk, so a container would add a layer without removing one, and it would
cost the service unit's hardening. If your machines are already managed by
Compose or Kubernetes, give the forge a small virtual machine of its own; the
first-boot file works there unchanged.

## Render the first-boot file

From a clone of the Vole repository, on your own computer:

```sh
cd deploy/cloud-init

HOSTNAME=forge.example.com \
ADMIN_ACCOUNT=admin \
ADMIN_EMAIL=you@example.com \
ADMIN_SSH_KEY="$(cat ~/.ssh/id_ed25519.pub)" \
VOLE_PACKAGE_URL=https://rodent.software/vole/releases/v0.2.0/artifacts/vole_0.2.0-1_amd64.deb \
  ./render.sh > user-data.yaml
```

Open `user-data.yaml` before you paste it. It is the whole setup, and it is the
last chance to notice a wrong account name: names are permanent.

The values you pass. Everything else has a working default.

| Variable | Default | What it does |
|---|---|---|
| `HOSTNAME` | required | The name the instance answers on. It becomes `public_url`, and passkeys bind to it |
| `ADMIN_ACCOUNT` | required | The first account, made an instance admin. Permanent |
| `ADMIN_SSH_KEY` | required | That account's public key |
| `VOLE_PACKAGE_URL` | required | The `.deb` for the machine's architecture |
| `ADMIN_EMAIL` | empty | Contact address for the certificate authority |
| `INSTANCE_NAME` | `Vole` | What the landing page calls this forge |
| `TLS_MODE` | `acme` | `proxy` leaves TLS to a proxy you run, and serves plain HTTP on loopback |

`render.sh` needs `envsubst`, which is in `gettext-base` on Debian and Ubuntu or
`gettext` elsewhere. Without it, edit `deploy/cloud-init/vole.yaml` by hand: each
placeholder is a value with the same name.

## Create the machine

One Ubuntu 24.04 or Debian 13 machine, 2 vCPU, 4 GB of memory, and 40 GB of disk
is enough for a small team. Raise the disk if you expect big pushes or LFS. These
are the settings that differ by provider:

| Provider | Image | Size | Where the first-boot file goes | Firewall |
|---|---|---|---|---|
| Hetzner Cloud | Ubuntu 24.04 (Debian 13 works too) | CX22: 2 vCPU, 4 GB, 40 GB | **Cloud config** on **Add Server** | a **Firewall** in the project. A new server is open until you add one |
| DigitalOcean | Ubuntu 24.04 LTS x64 (Debian 13 works too) | Basic: 2 vCPU, 4 GB, 80 GB | **Advanced options → user data** on **Create Droplet** | a **Cloud Firewall** under Networking. A new droplet is open until you add one |
| AWS | Ubuntu Server 24.04 LTS (HVM), published by Canonical | `t3.medium`: 2 vCPU, 4 GB, 40 GiB gp3, encrypted | **Advanced details → User data** on **Launch instance** | the security group you create during launch. A new instance allows nothing inbound, so it is required |

On every provider:

- Use the SSH key you rendered into the file, not a new one.
- Turn backups on. They are a snapshot of the machine, not a backup of the
  instance — see [backups](#backups-are-still-your-job).
- Give the machine a public IPv4 address. On AWS that means the default VPC's
  public subnet with **auto-assign public IPv4** enabled; without a public
  address the machine cannot fetch its package or its certificate.
- Turn monitoring on where it is free. It is the quickest way to see a build
  filling the disk.

An Elastic IP (or a reserved address) is optional. It keeps the address across a
stop and start, which saves one DNS edit; both the name in `public_url` and the
SSH host key clients pin survive an address change, so it is convenience rather
than correctness.

## Ports the server needs open

| Direction | Protocol | Port | Source |
|---|---|---|---|
| in | tcp | 22 | your team's addresses, for shell access |
| in | tcp | 2222 | your team's addresses. This is Git over SSH, the write transport |
| in | tcp | 80 | anywhere, for the certificate challenge |
| in | tcp | 443 | anywhere |
| out | any | any | anywhere, so the server can fetch its package and certificate |

AWS labels the first column **Type**: use SSH for port 22 and Custom TCP for the
rest. Restricting 2222 to your team is the cheapest way to keep the write side
private; if you leave it open, Vole still authenticates every connection by key.

## A machine you already have

If the machine is already running and you have shell access, install the package
and point it at your name. This is the same result the first-boot script
produces, done by hand.

```sh
# On the machine, as a user with sudo.
curl -fsSLO https://rodent.software/vole/releases/v0.2.0/artifacts/vole_0.2.0-1_amd64.deb
sudo apt install ./vole_0.2.0-1_amd64.deb
```

The package creates the `vole` service account, `/var/lib/vole`, and an instance
under the shipped configuration. Then write the configuration people will reach:

```toml
# /etc/vole/vole.toml
data_dir = "/var/lib/vole/data"

http_addr  = ":80"
https_addr = ":443"
public_url = "https://forge.example.com"
acme_email = "you@example.com"

ssh_addr = "0.0.0.0:2222"
```

Ports 80 and 443 are below 1024, and the packaged unit drops every capability, so
grant the one that binds them:

```sh
sudo install -d -m 0755 /etc/systemd/system/vole.service.d
sudo tee /etc/systemd/system/vole.service.d/bind.conf >/dev/null <<'EOF'
[Service]
CapabilityBoundingSet=CAP_NET_BIND_SERVICE
AmbientCapabilities=CAP_NET_BIND_SERVICE
EOF
```

Then create the first account and start the service:

```sh
sudo systemctl daemon-reload
sudo -u vole vole admin --config /etc/vole/vole.toml \
  account create admin --key /tmp/your-key.pub --role admin
sudo systemctl enable --now vole
```

`--role admin` is what makes this account an instance admin. The first one has to
be granted on the host; after that, admins can manage the instance over SSH with
`vole admin --remote`. Continue with [point the name at
it](#point-the-name-at-it) and [check it works](#check-it-works).

If you would rather run a proxy than let Vole hold the certificate, leave
`https_addr` empty, set `http_addr = "127.0.0.1:8080"`, and name the header your
proxy sets with the client address:

```toml
git_http_client_ip_header = "X-Forwarded-For"
```

## What happens on first boot

The machine installs the package, writes a configuration that answers on your
name, creates the first account as an instance admin, and starts the service.
That takes about two minutes.

Vole then obtains its own TLS certificate, so there is no proxy to configure. The
certificate is requested the first time a browser arrives on the name, so the
first visit after DNS starts answering can take a few seconds; if it fails, wait a
minute and reload.

When it is up:

- `https://forge.example.com` is the forge.
- `ssh://git@forge.example.com:2222/` is where repositories are cloned from.
- The account you created is an instance admin. It has no passkey yet, so the
  browser cannot sign it in until you issue one.

Your own shell access to the machine is on port 22 and stays useful for upgrades
and backups. Vole's Git over SSH is on port 2222 and is a separate listener.

## Point the name at it

Create an `A` record for `forge.example.com` pointing at the machine's IPv4
address, wherever the name's DNS lives. Vole cannot obtain a certificate for a
name that does not resolve to it yet, and it retries, so a record created a few
minutes after the machine is fine.

## Check it works

Open `https://forge.example.com`. The first request may take a few seconds while
the certificate is issued; if it fails, wait a minute and reload.

Issue a passkey for the admin account from your laptop:

```sh
vole admin --remote ssh://git@forge.example.com:2222 account invite admin
```

Then create a repository, and clone it:

```sh
vole admin --remote ssh://git@forge.example.com:2222 repo create demo --owner admin
vole admin --remote ssh://git@forge.example.com:2222 acl set-default-role demo read
git clone ssh://git@forge.example.com:2222/demo.git
```

## Adding a CI runner

A runner is a second machine, not a second process: it executes repository code
and can read every secret a job declares. Create it the same way, but render the
runner's file, and open only port 22.

```sh
./render.sh runner > runner-user-data.yaml    # FORGE_HOST=forge.example.com and VOLE_PACKAGE_URL
```

The runner needs one more step per repository before it takes work; see
[CI runners](runner.md).

## If something is not right

- **Everything times out.** The firewall or security group has no inbound rule
  for the port, or the machine has no public IPv4 address.
- **The browser shows a certificate warning.** DNS is not answering with the
  server's address yet, or ports 80 and 443 are blocked. Check
  `dig +short forge.example.com`, then `journalctl -u vole | grep -i acme`.
- **The server is up but the forge is not.** First-boot output is in
  `/var/log/vole-first-boot.log`; the service log is `journalctl -u vole`. The
  usual cause is a package URL that 404s or is for the other architecture.
- **Nothing listens on 2222.** The firewall is not applied to the server, or its
  source addresses do not include where you are pushing from.
- **Pushing is refused.** `vole whoami --remote ssh://git@forge.example.com:2222`
  says which account your key is; if it is not the one you expected, the key was
  not the one in `user-data.yaml`.

## First boot happens once

The file you paste configures the machine when it is created and then never
again. Editing it afterwards changes nothing — that is how cloud-init works, not a
limitation of this page.

To change something later, edit the instance's configuration and restart it:

```sh
sudo -e /etc/vole/vole.toml
sudo systemctl restart vole
```

To change something the first boot did — the account name, the TLS arrangement —
create a new machine. That is cheap; the repositories come with a clone.

## Backups are still your job

A cloud's daily snapshot is the fastest way to get a machine back after a bad
upgrade, and it is not a backup of the instance. Two of Vole's files must be kept
apart from any copy of the data directory: the SSH host key that people's clients
pin, and `secrets.key`, which unseals repository secrets. A copy that holds both
the data and that key is a copy of plaintext.

The procedure that covers this is short, and worth running once before you trust
it:

- [Operations § Back up an instance](../operations.md#back-up-an-instance)
- [Operations § Restore an instance](../operations.md#restore-an-instance)

## Upgrading

The first boot is not configuration management. Upgrades are a package install on
the machine:

- [Packages § Upgrading](../packaging.md#upgrading)

`users.db` is migrated in place the first time a newer binary reads it, and that
migration cannot be undone, so take a backup first.

## The files behind these guides

Everything above lives under `deploy/` in this repository: the two first-boot
files (`cloud-init/vole.yaml` and `cloud-init/runner.yaml`) and
`cloud-init/render.sh`, which fills them in. Read them before you run them; they
are short, and `deploy/README.md` says why they are the whole deployment story.
