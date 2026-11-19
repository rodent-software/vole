# Packages and upgrades

Vole provides `.deb`, `.rpm`, and Arch packages for `amd64` and `arm64`. This
page describes the installed files, service sandbox, and upgrade procedure. For
installation, see [Install](install.md).

## Package repositories

Each release publishes its packages inside `apt/`, `yum/`, and
`pacman/<arch>/` as well as at the release root. The `apt/` tree is a flat
Debian repository, `yum/` is an RPM repository, and each `pacman/<arch>/` is a
signed Arch repository with `vole.db` and `vole.files`. A channel URL works as a
package source for all three clients.
[Install from the package repository](install.md#install-from-the-package-repository)
shows the source lines, the upgrade commands, and how the signed repositories
are verified.

The apt and yum trees carry both architectures, while pacman has one database
per architecture: clients use `pacman/$arch`, which expands to `x86_64` or
`aarch64`. Debian and Ubuntu read `Packages` and the signed
`Release`/`InRelease` file; Fedora, RHEL, and Rocky read `repodata/repomd.xml`
and its signature; Arch reads `vole.db`, `vole.files`, and each package's
detached `.sig`. The RPMs and Arch packages are signed individually. Move the
channel to a new release to publish it; a machine following the channel picks
the new version up with its next upgrade.

## What the package installs

| Path | Purpose |
|---|---|
| `/usr/bin/vole` | Vole binary with the release version embedded |
| `/usr/lib/systemd/system/vole.service` | Hardened forge service |
| `/usr/lib/systemd/system/vole-runner.service` | Runner service, disabled until configured |
| `/etc/vole/vole.toml` | Forge configuration, preserved as a conffile or Arch backup entry |
| `/etc/vole/runner.env` | Runner arguments, preserved as a conffile or Arch backup entry |
| `/etc/containers/registries.conf.d/50-vole-runner.conf` | Short-name registry resolution for rootless Podman |
| `/etc/containers/containers.conf.d/50-vole-runner.conf` | `cgroupfs` configuration for the system runner unit |
| `/usr/share/vole/sshd/vole.conf` | sshd drop-in for the front door; shipped, never installed |
| `/usr/lib/vole/ssh-shell` | Login shell of the `git` account: runs one command, refuses the rest |
| `/usr/lib/tmpfiles.d/vole.conf` | Creates `/run/vole` as `vole:git` mode `2770` at boot |
| `/usr/share/doc/vole/` | `LICENSE` and `NOTICE` |
| `/var/lib/vole/data` | Repositories, databases, objects, logs, secrets, and host key |

The packages depend on Git and system SQLite: `libsqlite3-0` on Debian and
Ubuntu, `sqlite-libs` on Fedora, RHEL, and Rocky, or `sqlite` on Arch. The
standalone binary has the same runtime requirements; see
[Install a release binary](install.md#install-a-release-binary).

Installation creates the `vole` service account, creates a `git` account for the
SSH front door, and initializes the data directory. It does not create an
instance admin, enable the forge service, or touch `/etc/ssh`: putting sshd in
front of Vole is a change to your sshd, so the drop-in is shipped and not
installed. `/usr/share/vole/sshd/vole.conf` opens with the four steps.

The `git` account runs the forced command sshd hands it and has no access to
`/var/lib/vole`. If the machine already has a `git` account for another forge,
the package leaves it alone — including its shell — and says so at install time.
Create your own account for Vole, set `ssh_user` to it, and change the `Match`
line in your copy of the drop-in to name it.
Follow [Deploy a server](deploy/index.md) to configure the origin, create the
first admin, and start Vole. Follow [Set up a runner](deploy/runner.md) to
configure the separate runner unit.

Run local administration as the service user so new files retain the correct
ownership:

```sh
sudo -u vole vole admin --config /etc/vole/vole.toml account list
```

## Service sandbox

The forge unit drops capabilities, sets `UMask=0027`, provides private temporary
and device trees, hides other processes, and makes `/var/lib/vole` its only
writable path. The front door adds one exception, `/run/vole`, for the socket
`sshd`'s forced command connects to; it needs no capability because `sshd` owns
port 22. `MemoryDenyWriteExecute=true` is appropriate because the forge
runs no JIT.

To bind HTTP port 80 or HTTPS port 443, add only `CAP_NET_BIND_SERVICE`:

```ini
# /etc/systemd/system/vole.service.d/bind.conf
[Service]
CapabilityBoundingSet=CAP_NET_BIND_SERVICE
AmbientCapabilities=CAP_NET_BIND_SERVICE
```

Run `systemctl daemon-reload` and restart Vole after creating that drop-in. Do
not run the forge as root or relax its unit for CI; the runner has a separate
unit and security model.

## Upgrading

Database migrations run in place and cannot be rolled back by installing an
older binary. Back up and test recovery before upgrading:

### 1. Back up the instance

Follow [Back up an instance](operations.md#back-up-an-instance), including
`instance.db`, `runs.db`, secrets, repositories, objects, logs, and host keys.

### 2. Install the new package

Install with `dpkg -i`, `apt install ./<package>`, `dnf install ./<package>`, or
`pacman -U ./<package>`. On a machine pointed at the channel repository, use the
package manager instead: `sudo apt update && sudo apt upgrade vole`,
`sudo dnf upgrade vole`, or `sudo pacman -Syu vole`. The new release is available
once the channel names it. A prerelease such as `0.1.0-rc2` is
`0.1.0rc2-1` in an Arch package, because Arch's package version cannot carry a
semver hyphen.

Upgrading also creates the `git` account and `/run/vole` the first time this
version is installed, whether or not you intend to use the front door. An existing
`git` account is left alone; the install says so, and `ssh_user` is how you point
Vole at an account of your own.

### 3. Rename a pre-channel account database

If `data/` still holds `users.db`, this version reads `instance.db` and will
refuse to start rather than create an empty one beside it. Move the file and its
write-ahead sibling as described in
[Upgrade to the instance database](operations.md#upgrade-to-the-instance-database).
An instance installed from a package has no `data/channels.db`; only one tracking
`main` in the release-channel window can have that file.

### 4. Restart the service

Restart it if the package manager did not:

```sh
sudo systemctl restart vole
```

### 5. Verify the upgrade

Check `vole version`, the service log, account sign-in, an SSH clone, and CI
runner connectivity.

Upgrade the instance before its runners. See
[Set up a runner § Upgrade](deploy/runner.md#upgrade).

## Next

- [Operations](operations.md) — back up and restore the installed state.
- [Deploy a server](deploy/index.md) — configure the packaged forge.
- [Install](install.md) — install a package or standalone binary.
