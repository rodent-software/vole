# Install

Install Vole on Linux from a package repository, a package file, a release
binary, or a source build. Each path ends with the same check: `vole version`
prints the installed version.

| Method | Best for | Requirements |
|---|---|---|
| [Package repository](#install-from-the-package-repository) | Servers that should upgrade with `apt`, `dnf`, or `pacman` | A public channel and `sudo` access |
| [Package file](#install-a-package-file) | Debian, Ubuntu, Fedora, RHEL, Rocky, or Arch servers | `sudo` access |
| [Release binary](#install-a-release-binary) | Another Linux machine | Git and SQLite with FTS5 |
| [Build from source](#build-from-source) | Developing Vole or using an unsupported platform | Go, a C compiler, and Git |

Download packages and binaries from the
[Vole release page](https://rodent.software/vole/releases). Releases provide
`amd64` and `arm64` files, `SHA256SUMS`, a detached signature over that list,
and the release public key. The package repositories and the checksum list are
signed, so a modified download or a different package fails verification; see
[Verify a direct download](#verify-a-direct-download).

## Install from the package repository

Every release publishes a Debian repository at `apt/`, an RPM repository at
`yum/`, and an Arch repository at `pacman/$arch/`, and signs all three. They are
served through a channel — a URL that follows one release and can move to the
next ([Releases § Channels](releases.md#channels)) — so a source line keeps
working when a new release is published. Follow the `stable` channel on Debian
or Ubuntu:

```sh
sudo install -d -m 0755 /etc/apt/keyrings
sudo curl -fsSL https://rodent.software/vole/channels/stable/vole-release-key.asc \
  -o /etc/apt/keyrings/vole.asc
gpg --show-keys --with-fingerprint /etc/apt/keyrings/vole.asc
echo 'deb [signed-by=/etc/apt/keyrings/vole.asc] https://rodent.software/vole/channels/stable/apt ./' \
  | sudo tee /etc/apt/sources.list.d/vole.list
sudo apt update
sudo apt install vole
```

On Fedora, RHEL, or Rocky:

```sh
sudo curl -fsSL https://rodent.software/vole/channels/stable/vole-release-key.asc \
  -o /etc/pki/rpm-gpg/RPM-GPG-KEY-vole
sudo rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-vole
sudo tee /etc/yum.repos.d/vole.repo >/dev/null <<'EOF'
[vole]
name=Vole
baseurl=https://rodent.software/vole/channels/stable/yum/
enabled=1
gpgcheck=1
repo_gpgcheck=1
gpgkey=file:///etc/pki/rpm-gpg/RPM-GPG-KEY-vole
EOF
sudo dnf install vole
```

On Arch Linux, import the same key into pacman's keyring and add the repository:

```sh
curl -fsSLO https://rodent.software/vole/channels/stable/vole-release-key.asc
sudo pacman-key --add vole-release-key.asc
sudo pacman-key --lsign-key 01A6F610DBD731DD3C2321C52D74BC712CE88523
sudo tee -a /etc/pacman.conf >/dev/null <<'EOF'
[vole]
Server = https://rodent.software/vole/channels/stable/pacman/$arch
SigLevel = Required DatabaseRequired
EOF
sudo pacman -Syu vole
```

`$arch` expands to `x86_64` or `aarch64`. Run `sudo pacman-key --init` first if
this machine has never initialized its keyring.

`gpg --show-keys` prints the fingerprint before anything is trusted. Compare it
with the copy of the same key committed in the source repository at
`packaging/keys/vole-release.asc`: that file travels through Git rather than
through the package host, which is what makes the comparison meaningful. The
release also attaches the key as `vole-release-key.asc` and writes the
fingerprint to `vole-release-key.fingerprint`. The fingerprint passed to
`pacman-key --lsign-key` above is the same value.

The apt and yum repositories carry both architectures; pacman uses the `$arch`
URL above. Each client installs the package for its own architecture. Upgrades
arrive with the package manager:

```sh
sudo apt update && sudo apt upgrade vole
sudo dnf upgrade vole
sudo pacman -Syu vole
```

Apt verifies `InRelease` (or `Release` plus `Release.gpg`) and the hashes it
carries for every `.deb`. Dnf verifies `repomd.xml.asc` and, with `gpgcheck=1`,
each RPM's signature. Pacman verifies `vole.db` and `vole.files` and each
package's detached `.sig`. A missing or wrong signature fails the update or
install instead of accepting the package.

A mirror that does not carry the key can still serve the files. Trusting it is a
deliberate downgrade: use `[trusted=yes]` without `signed-by` for apt,
`gpgcheck=0`/`repo_gpgcheck=0` for dnf, and `SigLevel = Never` for pacman, with
the checksum and transport caveats [Verify a direct download](#verify-a-direct-download)
describes.

The repository must be readable by anonymous visitors. A private repository
answers package managers with `404`; mirror the packages or install from a file
instead.

A channel follows exactly one release, and a file attached to that release is
served at `/<repo>/channels/<channel>/<path>`. To pin a version instead of
following a channel, replace `/channels/stable` with the release path, for
example `https://rodent.software/vole/releases/v0.2.0/artifacts`; the source
then stays on that release until you change it. A pinned apt source therefore
ends in `/releases/v0.2.0/artifacts/apt`.

## Install a package file

Download the `.deb`, `.rpm`, or `.pkg.tar.zst` for your architecture,
`SHA256SUMS`, `SHA256SUMS.asc`, and `vole-release-key.asc`. Verify the download
with [Verify a direct download](#verify-a-direct-download), then install it:

```sh
sudo dpkg -i vole_0.2.0-1_amd64.deb               # Debian or Ubuntu
sudo dnf install ./vole-0.2.0-1.x86_64.rpm        # Fedora, RHEL, or Rocky
sudo pacman -U vole-0.2.0-1-x86_64.pkg.tar.zst    # Arch Linux
```

Use the `arm64` package on an ARM machine; its RPM and Arch architecture is
`aarch64`. A prerelease such as `0.1.0-rc2` is `0.1.0rc2-1` in Arch, because
Arch's package version cannot carry a semver hyphen.

The package installs `vole`, systemd units, and `/etc/vole/vole.toml`. It also
installs Git and SQLite as dependencies.

```sh
vole version
```

```text
0.2.0
```

The package does not create an instance admin or start the forge. To configure a
server, continue with [Deploy a server](deploy/index.md). For the package's paths
and upgrade procedure, see [Packages and upgrades](packaging.md).

## Verify a direct download

Every release attaches `SHA256SUMS`, its detached signature `SHA256SUMS.asc`,
and `vole-release-key.asc`. Verify the signature before trusting the checksum
list, then check the files you downloaded:

```sh
tag=v0.2.0
base=https://rodent.software/vole/releases/$tag/artifacts
curl -LO "$base/vole-release-key.asc"
curl -LO "$base/SHA256SUMS"
curl -LO "$base/SHA256SUMS.asc"
gpg --import vole-release-key.asc
gpg --verify SHA256SUMS.asc SHA256SUMS
sha256sum -c --ignore-missing SHA256SUMS
```

`gpg --verify` must print `Good signature`. Compare the key's fingerprint with
the copy committed at `packaging/keys/vole-release.asc` in the source
repository; the release path and the Git path are separate, so one compromised
host does not change both. `SHA256SUMS` covers every file attached to the
release, including the `apt/`, `yum/`, and pacman trees; `--ignore-missing`
checks the files you have and skips the rest.

HTTPS still authenticates the host that served the key. If that is not enough
for your threat model, clone the repository over SSH and compare the committed
key, or [build from source](#build-from-source).

## Install a release binary

These commands install the `amd64` binary for version 0.2.0 in `~/.local/bin`:

```sh
tag=v0.2.0
base=https://rodent.software/vole/releases/$tag/artifacts
curl -LO "$base/vole-linux-amd64"
curl -LO "$base/vole-release-key.asc"
curl -LO "$base/SHA256SUMS"
curl -LO "$base/SHA256SUMS.asc"
gpg --import vole-release-key.asc
gpg --verify SHA256SUMS.asc SHA256SUMS
sha256sum -c --ignore-missing SHA256SUMS
mkdir -p ~/.local/bin
install -m 0755 vole-linux-amd64 ~/.local/bin/vole
vole version
```

See [Verify a direct download](#verify-a-direct-download) for the fingerprint
check and what the signature does and does not prove.

Replace `vole-linux-amd64` with `vole-linux-arm64` on an ARM machine. Make sure
`~/.local/bin` is on your `PATH`.

The binary needs Git and `libsqlite3.so.0` built with FTS5. Install
`libsqlite3-0` on Debian or Ubuntu, `sqlite-libs` on Fedora, RHEL, or Rocky, or
`sqlite` on Arch.

## Build from source

Use this path when you want to change Vole. You need Git, a C compiler, and Go
with toolchain management. `go.mod` selects Go 1.27.4 and downloads that
toolchain when needed.

For a binary that matches the release build, also install the SQLite development
headers: `libsqlite3-dev` on Debian or Ubuntu, or `sqlite-devel` on Fedora or
RHEL. Then build from a checkout:

```sh
git clone <repository-url>
cd vole
go build -tags libsqlite3,sqlite_fts5 -o vole ./cmd/vole
./vole version
```

The `libsqlite3` tag links the system SQLite library, and `sqlite_fts5` enables
full-text search. For a local build without SQLite development headers, omit
`libsqlite3`; the resulting binary uses the driver's bundled SQLite:

```sh
go build -tags sqlite_fts5 -o vole ./cmd/vole
```

SQLite requires cgo, so do not set `CGO_ENABLED=0`. See
the source repository's `DEVELOPMENT.md` for tests and a throwaway development
instance.

## Next

[Quickstart](quickstart.md) takes an installed binary to a repository with a
first commit and an issue.
