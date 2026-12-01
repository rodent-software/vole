# Packages and upgrades

Vole provides `.deb`, `.rpm`, and Arch packages for `amd64` and `arm64`, and an
MSI for Windows `amd64`. This page describes the installed files, the service,
and the upgrade procedure. For installation, see [Install](install.md).

## Package repositories

Each release publishes its packages inside `apt/`, `yum/`, and
`pacman/<arch>/` as well as at the release root. The `apt/` tree is a flat
Debian repository, `yum/` is an RPM repository, and each `pacman/<arch>/` is a
signed Arch repository with `vole.db` and `vole.files`. A channel URL works as a
package source for all three clients.
[Add the repository by hand](install.md#add-the-repository-by-hand)
has the source lines for each distribution.

The apt and yum trees carry both architectures, while pacman has one database
per architecture: clients use `pacman/$arch`, which expands to `x86_64` or
`aarch64`. Move the channel to a new release to publish it; a machine following
the channel picks the new version up with its next upgrade.

Each release also attaches `install.sh`, served at
`/<repo>/channels/<channel>/install.sh`. It writes the key and source lines
above for the distribution it detects, then runs the package manager; on an
unsupported distribution it stops and points at the manual commands. On macOS it
installs the release binary into `/usr/local/bin` as root or `~/.local/bin`
otherwise, after checking it against `SHA256SUMS`, and it refuses when Homebrew
already owns the `vole` command. The armored copy it downloads is
`packaging/keys/vole-release.asc` verbatim, and the script pins that file's
SHA-256 and the key fingerprint, so rotating the release key means updating both
constants in the same change.

### Repository signature verification

Apt verifies `InRelease` (or `Release` plus `Release.gpg`) and the hashes it
carries for every `.deb`. Dnf verifies `repomd.xml.asc` and, with `gpgcheck=1`,
each RPM's signature. Pacman verifies `vole.db` and `vole.files` and each
package's detached `.sig`. A missing or wrong signature fails the update or
install instead of accepting the package.

The installation commands and the install script download the public key from
the same channel. The script checks the key's SHA-256 and fingerprint before
writing anything and fails closed on a mismatch. To verify the key
independently, compare its fingerprint with the copy committed at
`packaging/keys/vole-release.asc` in the source repository. The release also
attaches the key as `vole-release-key.asc` and its fingerprint as
`vole-release-key.fingerprint`. The Git checkout and the release host are
separate paths, so one compromised host does not change both copies.

### Pin a release

A channel follows exactly one release. To stay on a particular version, replace
`/channels/stable` in the package source with that release's artifact path, for
example `https://rodent.software/vole/releases/v0.2.0/artifacts`. A pinned apt
source therefore ends in `/releases/v0.2.0/artifacts/apt`. Change the source
when you are ready to upgrade.

## Verify a direct download

Every release attaches `SHA256SUMS`, its detached signature `SHA256SUMS.asc`,
and `vole-release-key.asc`. Set `tag` to the release you downloaded, then verify
the signature before trusting the checksum list:

```sh
tag=v0.2.0
base=https://rodent.software/vole/releases/$tag/artifacts
curl -fLO "$base/vole-release-key.asc"
curl -fLO "$base/SHA256SUMS"
curl -fLO "$base/SHA256SUMS.asc"
gpg --import vole-release-key.asc
gpg --verify SHA256SUMS.asc SHA256SUMS
sha256sum -c --ignore-missing SHA256SUMS
```

`gpg --verify` must print `Good signature`. Compare the key's fingerprint with
the committed copy described in
[Repository signature verification](#repository-signature-verification).
`SHA256SUMS` covers every file attached to the release, including the `apt/`,
`yum/`, and pacman trees and the macOS binaries; `--ignore-missing` checks the
files you downloaded and skips the rest.

On macOS, `sha256sum` is not installed by default: use
`shasum -a 256 -c --ignore-missing SHA256SUMS`, and install `gpg` first if you
need to verify the signature (`brew install gnupg`).

HTTPS authenticates the host that served the key. If that is not enough for your
threat model, clone the source repository over SSH and compare the committed
key, or build Vole from that checkout.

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

The packages depend on Git and nothing else. SQLite is compiled into the binary
by a pure-Go driver, so the executable is static and no package names a runtime
database library. That is also what lets the release publish one Linux binary
and two macOS binaries that run without a matching system SQLite; see
[Install a release binary](install.md#install-a-release-binary) and
[Install on macOS](install.md#install-on-macos).

Installation creates the `vole` service account, creates a `git` account for the
SSH front door, and initializes the data directory. It does not create an
instance admin, enable the forge service, or touch `/etc/ssh`: putting sshd in
front of Vole is a change to your sshd, so the drop-in is shipped and not
installed. `/usr/share/vole/sshd/vole.conf` opens with the four steps.

## The Windows package

The Windows release artifact is `vole-windows-amd64.msi`, built by
`packaging/windows/vole.wxs`. It is compiled with
[wixl](https://wiki.gnome.org/msitools) rather than the WiX toolset: WiX refuses
to build an MSI anywhere but Windows (it canonicalizes every relative path
against `C:\`), and the release runs on a Linux runner. wixl implements the WiX
v3 schema, which is why the source is version 3. Its limits shape the package:
the MSI cannot preserve files across an uninstall, cannot edit `PATH`, and
cannot schedule rollback actions, so the configuration and the data directory
belong to `vole service install` instead of the package.

| Path | Purpose |
|---|---|
| `%ProgramFiles%\Vole\vole.exe` | Vole binary with the release version embedded |
| `%ProgramFiles%\Vole\LICENSE`, `NOTICE` | The same documents the Linux package installs |
| `%ProgramData%\Vole\vole.toml` | Configuration, written by `vole service install` when absent; not a package file |
| the configured `data_dir` | Repositories, databases, objects, logs, secrets, and host key; not a package file |

The MSI registers the `Vole` service by running the binary's own
`vole service install`, so the account, recovery actions, and command line are
the same for an MSI, `install.ps1`, and a hand-run install. The service runs as
the virtual account `NT SERVICE\Vole`, starts automatically with a short delay,
and restarts after a failure. The install prepares the data directory and the
configuration's access list for that account and starts the service; `uninstall`
stops and deletes the service before the files go, and leaves the configuration
and the instance data in place.

Upgrading is installing a newer MSI: wixl schedules the old product's removal
before the new files are copied, so the running service is stopped before its
executable would be locked. Pre-release tags have no MSI — an MSI version cannot
carry a pre-release suffix here, and wixl cannot express the same-version
upgrade that would let a release candidate and the final release share one — so
those releases publish the Windows binary only.

The MSI is not Authenticode-signed yet, so Windows shows an unknown-publisher
prompt. Verify the download against the GPG-signed `SHA256SUMS` instead. See
[Windows packaging](https://rodent.software/vole/n/408) for signing and winget.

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
`instance.db`, the secrets key, repositories, objects, logs, and host keys.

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
