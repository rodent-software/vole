# Install

Install the current stable Vole release on Linux with your package manager, on
macOS from a standalone binary, or on Windows from an MSI. Packages and binaries
are available for `amd64` and `arm64`; Windows is `amd64` only.

| Method | Best for | Requirements |
|---|---|---|
| [Install script](#install-with-the-install-script) | Most installations; one command, then upgrades through the package manager | `curl` or `wget` and `sudo` |
| [Package repository by hand](#add-the-repository-by-hand) | Inspecting each change to the package manager | `sudo` access |
| [Package file](#install-a-package-file) | Installing without adding a repository | `sudo` access |
| [Release binary](#install-a-release-binary) | A user-local installation on Linux | Git |
| [Install on macOS](#install-on-macos) | A Mac client, or a laptop forge | `curl` or `wget`, and `sudo` for a system install |
| [Install on Windows](#install-on-windows) | A Windows server, or a Windows client | PowerShell as administrator |
| [Build from source](#build-from-source) | Developing Vole or using an unsupported platform | Go and Git |

## Install with the install script

```sh
curl -fsSL https://rodent.software/vole/channels/stable/install.sh | sudo sh
```

The script detects your distribution and architecture, installs the release key
and a package source, and runs the matching package manager. It writes ordinary
repository configuration, so later upgrades stay `apt upgrade`, `dnf upgrade`, or
`pacman -Syu`. On macOS there is no package manager to hand the install to, so it
installs the release binary itself; see [Install on macOS](#install-on-macos).

To read it before running it:

```sh
curl -fsSLO https://rodent.software/vole/channels/stable/install.sh
less install.sh
sudo sh install.sh
```

The script pins the release key's SHA-256 and fingerprint and refuses a key that
does not match, so a host serving a different key cannot substitute one. It only
writes the key and repository files and hands the install to apt, dnf, or
pacman; package and repository signature checks stay with the package manager.
[Package repositories](packaging.md#package-repositories) describes the trust
model.

| Flag | Purpose |
|---|---|
| `--channel <name>` | Follow another release channel (default `stable`) |
| `--version <tag>` | Install one release, for example `--version v0.2.0` |
| `--repo-only` | Write the key and repository but do not install |
| `--dry-run` | Print the plan without changing anything |
| `--yes` | Accepted for callers that pass it |
| `--root <dir>` | Write configuration under a directory for an image build or a test; does not install |
| `--key <file>` | Use a local release key instead of downloading it |

The script supports Debian and Ubuntu, Fedora, RHEL, Rocky, and AlmaLinux, and
Arch Linux. On any other distribution it stops and points at the manual steps
below. On Arch it initializes the pacman keyring when one is missing; the manual
steps below assume it already exists.

Confirm the installation:

```sh
vole version
```

```text
0.2.0
```

The package installs Git, the `vole` command, systemd units, and
`/etc/vole/vole.toml`. It does not create an instance admin or start the forge.
See [Packages and upgrades](packaging.md) for installed paths, upgrades, and
version pinning.

## Add the repository by hand

Use these commands to make each change to your package manager yourself. They
configure the same key and repository as the install script and make the package
manager verify Vole's signed packages and repository metadata.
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

Then confirm the installation with `vole version`.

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

Install Git first. The binary is static and compiles SQLite in, so it has no
runtime library dependencies; that is also why a release binary works on any
Linux distribution, including one without a built package.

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

## Install on Windows

There is no package repository for Windows yet. The release publishes an MSI and
an `install.ps1` that downloads it, checks it against the release's
`SHA256SUMS`, and installs it. Run it from an elevated PowerShell:

```powershell
Invoke-WebRequest https://rodent.software/vole/channels/stable/install.ps1 -OutFile install.ps1
.\install.ps1
```

`-Version v0.2.0` installs a pinned release, `-Channel` follows another channel,
and `-DryRun` prints the plan without changing anything. To install the MSI
directly, download `vole-windows-amd64.msi` from the
[current stable release](https://rodent.software/vole/channels/stable) and run
`msiexec /i`. The MSI is not Authenticode-signed yet, so Windows will warn about
an unknown publisher; check the download against `SHA256SUMS`, which the release
signs with GPG, before running it.

The package installs `vole.exe` under `C:\Program Files\Vole` and registers the
`Vole` service, running as the virtual account `NT SERVICE\Vole`. It does not
ship a configuration: `vole service install` writes a documented default to
`%ProgramData%\Vole\vole.toml` the first time, and neither that file nor the
instance data is part of the package, so uninstalling leaves both in place.
Upgrading is installing a newer MSI.

Windows support covers the forge server and the CLI client, not the CI runner.
[Deploy on Windows](deploy/windows.md) covers the configuration, the firewall,
the first administrator, and upgrading.

## Install on macOS

macOS binaries are cross-compiled on Linux and attached to each release. The
install script detects macOS and installs the matching binary after checking it
against the release's `SHA256SUMS`:

```sh
curl -fsSL https://rodent.software/vole/channels/stable/install.sh | sh
```

Without `sudo` it installs into `~/.local/bin`, so it changes nothing outside
your home directory; run it under `sudo` to install into `/usr/local/bin` for the
whole machine. If Homebrew already manages `vole`, the script refuses and points
at `brew upgrade vole`; see [Install on macOS with Homebrew](deploy/macos.md#install-with-homebrew)
for the formula and its `brew services` lifecycle.

A Mac without the command line tools has a `/usr/bin/git` shim that pops a dialog.
If `git --version` does that, run `xcode-select --install` first; the installer
does not run any `git` command, but Vole needs Git to serve repositories.

To install the binary by hand instead:

```sh
curl -fLO https://rodent.software/vole/channels/stable/vole-darwin-arm64
install -D -m 0755 vole-darwin-arm64 ~/.local/bin/vole
vole version
```

On an Intel Mac, replace `vole-darwin-arm64` with `vole-darwin-amd64`. macOS 13
or later is required, which is the floor the Go toolchain sets. The binary
carries an ad-hoc signature, which is what Apple Silicon requires in order to
execute it; neither `curl` nor a package manager adds the quarantine attribute,
so Gatekeeper does not prompt. To verify the download first, follow
[Verify a direct download](packaging.md#verify-a-direct-download).

The same binary is the server, so a laptop instance works from a directory with
`vole admin init --dir .` and `vole serve`; see the
[Quickstart](quickstart.md). The Linux packages' systemd units and paths do not
apply, and this release does not ship a `launchd` unit.

## Build from source

Use this path when you want to change Vole. You need Git and Go with toolchain
management. `go.mod` selects Go 1.27.4 and downloads that toolchain when needed.
There is no C compiler to install: SQLite is compiled in by a pure-Go driver.

```sh
git clone https://rodent.software/vole.git
cd vole
go install ./cmd/vole
vole version
```

`go install` writes to `$(go env GOPATH)/bin`; make sure that directory is on
your `PATH`. A build from the source tree reports the commit it came from, with
`.dirty` when the tree had uncommitted changes, and a package or release build
reports only its tag:

```text
4f8a3da
```

The same source cross-compiles for the release targets, because no cgo is
involved:

```sh
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build ./cmd/vole
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build ./cmd/vole
```

See the source repository's `DEVELOPMENT.md` for tests and a throwaway
development instance.

## Next

- [Quickstart](quickstart.md) — create a local repository, push a commit, and
  open an issue.
- [Deploy a server](deploy/index.md) — configure a public forge and its first
  admin.
- [Packages and upgrades](packaging.md#upgrading) — upgrade an installed server.
