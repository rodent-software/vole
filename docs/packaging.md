# Packages and upgrades

Vole provides `.deb` and `.rpm` packages for `amd64` and `arm64`. This page
describes the installed files, service sandbox, and upgrade procedure. For
installation, see [Install](install.md).

## What the package installs

| Path | Purpose |
|---|---|
| `/usr/bin/vole` | Vole binary with the release version embedded |
| `/usr/lib/systemd/system/vole.service` | Hardened forge service |
| `/usr/lib/systemd/system/vole-runner.service` | Runner service, disabled until configured |
| `/etc/vole/vole.toml` | Forge configuration, preserved as a conffile |
| `/etc/vole/runner.env` | Runner arguments, preserved as a conffile |
| `/etc/containers/registries.conf.d/50-vole-runner.conf` | Short-name registry resolution for rootless Podman |
| `/etc/containers/containers.conf.d/50-vole-runner.conf` | `cgroupfs` configuration for the system runner unit |
| `/usr/share/doc/vole/` | `LICENSE` and `NOTICE` |
| `/var/lib/vole/data` | Repositories, databases, objects, logs, secrets, and host key |

The packages depend on Git and system SQLite: `libsqlite3-0` on Debian and
Ubuntu, or `sqlite-libs` on Fedora, RHEL, and Rocky. The standalone binary has
the same runtime requirements; see
[Install a release binary](install.md#install-a-release-binary).

Installation creates the `vole` service account and initializes the data
directory. It does not create an instance admin or enable the forge service.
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
writable path. `MemoryDenyWriteExecute=true` is appropriate because the forge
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

Install with `dpkg -i`, `apt install ./<package>`, or `dnf install ./<package>`.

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
