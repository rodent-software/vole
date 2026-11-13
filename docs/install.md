# Install

Install Vole on Linux with a package, a release binary, or a source build. Each
path ends with the same check: `vole version` prints the installed version.

| Method | Best for | Requirements |
|---|---|---|
| [Package](#install-a-package) | Debian, Ubuntu, Fedora, RHEL, or Rocky servers | `sudo` access |
| [Release binary](#install-a-release-binary) | Another Linux machine | Git and SQLite with FTS5 |
| [Build from source](#build-from-source) | Developing Vole or using an unsupported platform | Go, a C compiler, and Git |

Download packages and binaries from the
[Vole release page](https://rodent.software/vole/releases). Releases provide
`amd64` and `arm64` files plus `SHA256SUMS`. Vole does not currently sign release
artifacts, so checksums detect a corrupted or mismatched download; they do not
authenticate the server that supplied them.

## Install a package

Download the `.deb` or `.rpm` for your architecture and its `SHA256SUMS` file.
Verify the download, then install it:

```sh
sha256sum -c --ignore-missing SHA256SUMS
sudo dpkg -i vole_0.2.0-1_amd64.deb         # Debian or Ubuntu
sudo dnf install ./vole-0.2.0-1.x86_64.rpm # Fedora, RHEL, or Rocky
```

Use the `arm64` package on an ARM machine; its RPM architecture is `aarch64`.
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

## Install a release binary

These commands install the `amd64` binary for version 0.2.0 in `~/.local/bin`:

```sh
tag=v0.2.0
base=https://rodent.software/vole/releases/$tag/artifacts
curl -LO "$base/vole-linux-amd64"
curl -LO "$base/SHA256SUMS"
sha256sum -c --ignore-missing SHA256SUMS
mkdir -p ~/.local/bin
install -m 0755 vole-linux-amd64 ~/.local/bin/vole
vole version
```

Replace `vole-linux-amd64` with `vole-linux-arm64` on an ARM machine. Make sure
`~/.local/bin` is on your `PATH`.

The binary needs Git and `libsqlite3.so.0` built with FTS5. Install
`libsqlite3-0` on Debian or Ubuntu, or `sqlite-libs` on Fedora, RHEL, or Rocky.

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
