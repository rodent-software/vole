# Install

Install the current stable Vole release on Linux with your package manager.
Packages and standalone binaries are available for `amd64` and `arm64`.

| Method | Best for | Requirements |
|---|---|---|
| [Package repository](#install-from-the-package-repository) | Most installations; upgrades through `apt`, `dnf`, or `pacman` | `sudo` access |
| [Package file](#install-a-package-file) | Installing without adding a repository | `sudo` access |
| [Release binary](#install-a-release-binary) | A user-local installation | Git and SQLite with FTS5 |
| [Build from source](#build-from-source) | Developing Vole or using an unsupported platform | Go, a C compiler, and Git |

## Install from the package repository

Use the `stable` repository to install Vole now and upgrade it with your package
manager later. The commands below configure the package manager to verify Vole's
signed packages and repository metadata.
[Package repositories](packaging.md#package-repositories) explains the signature
checks and how to verify the release key independently.

### Debian or Ubuntu

```sh
sudo install -d -m 0755 /etc/apt/keyrings
sudo curl -fsSL https://rodent.software/vole/channels/stable/vole-release-key.asc \
  -o /etc/apt/keyrings/vole.asc
echo 'deb [signed-by=/etc/apt/keyrings/vole.asc] https://rodent.software/vole/channels/stable/apt ./' \
  | sudo tee /etc/apt/sources.list.d/vole.list
sudo apt update && sudo apt install vole
```

### Fedora, RHEL, or Rocky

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

### Arch Linux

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

Run `sudo pacman-key --init` first if this machine has never initialized its
keyring. Pacman expands `$arch` to `x86_64` or `aarch64`; apt and dnf select the
architecture automatically.

Confirm the installation:

```sh
vole version
```

```text
0.2.0
```

The package installs Git and SQLite, the `vole` command, systemd units, and
`/etc/vole/vole.toml`. It does not create an instance admin or start the forge.
See [Packages and upgrades](packaging.md) for installed paths, upgrades, and
version pinning.

## Install a package file

Download one `.deb`, `.rpm`, or `.pkg.tar.zst` for your architecture from the
[current stable release](https://rodent.software/vole/channels/stable). To check
its signature and checksum before installing it, follow
[Verify a direct download](packaging.md#verify-a-direct-download).

From the download directory, run the command for your distribution:

```sh
sudo apt install ./vole_*.deb       # Debian or Ubuntu
sudo dnf install ./vole-*.rpm       # Fedora, RHEL, or Rocky
sudo pacman -U ./vole-*.pkg.tar.zst # Arch Linux
```

Then confirm the installation with `vole version`.

## Install a release binary

Install Git and SQLite first: `libsqlite3-0` on Debian or Ubuntu, `sqlite-libs`
on Fedora, RHEL, or Rocky, or `sqlite` on Arch. SQLite must include FTS5.

These commands download the current stable `amd64` binary and install it in
`~/.local/bin`. To verify the binary before installing it, follow
[Verify a direct download](packaging.md#verify-a-direct-download).

```sh
curl -fLO https://rodent.software/vole/channels/stable/vole-linux-amd64
install -D -m 0755 vole-linux-amd64 ~/.local/bin/vole
vole version
```

On ARM, replace `vole-linux-amd64` with `vole-linux-arm64`. Make sure
`~/.local/bin` is on your `PATH`.

## Build from source

Use this path when you want to change Vole. You need Git, a C compiler, and Go
with toolchain management. `go.mod` selects Go 1.27.4 and downloads that
toolchain when needed.

For a binary that matches the release build, also install the SQLite development
headers: `libsqlite3-dev` on Debian or Ubuntu, or `sqlite-devel` on Fedora or
RHEL. Then install it from a checkout:

```sh
git clone https://rodent.software/vole.git
cd vole
go install -tags libsqlite3,sqlite_fts5 ./cmd/vole
vole version
```

`go install` writes to `$(go env GOPATH)/bin`; make sure that directory is on
your `PATH`. A build from the source tree reports the revision it came from, and
a package or release build reports only its tag:

```text
0.2.0-devel+4f8a3da
```

The `libsqlite3` tag links the system SQLite library, and `sqlite_fts5` enables
full-text search. For a local build without SQLite development headers, omit
`libsqlite3`; the resulting binary uses the driver's bundled SQLite:

```sh
go install -tags sqlite_fts5 ./cmd/vole
```

SQLite requires cgo, so do not set `CGO_ENABLED=0`. See
the source repository's `DEVELOPMENT.md` for tests and a throwaway development
instance.

## Next

- [Quickstart](quickstart.md) — create a local repository, push a commit, and
  open an issue.
- [Deploy a server](deploy/index.md) — configure a public forge and its first
  admin.
- [Packages and upgrades](packaging.md#upgrading) — upgrade an installed server.
