# Install

Three ways to get a `vole` binary. Pick the one that matches the machine you will
run it on. Every way ends the same: `vole version` prints a version.

| Way | Use it when | Needs |
|---|---|---|
| [Package](#package) | The machine runs Debian, Ubuntu, Fedora, RHEL, or Rocky | Nothing; the package pulls in Git and SQLite |
| [Release binary](#release-binary) | Another Linux machine, `amd64` or `arm64` | Git, and `libsqlite3` with FTS5 |
| [Build from source](#build-from-source) | You are changing Vole, or no binary fits | Go 1.27.4, a C compiler, SQLite headers |

You also want an SSH key. Vole uses it to recognise you when you push, and a key
you already use with another forge works.

## Package

Download the `.deb` or `.rpm` for the machine's architecture from the
[release page](https://rodent.software/vole/releases), then install it with the
system package manager:

```sh
sudo dpkg -i vole_0.2.0-1_amd64.deb        # Debian, Ubuntu
sudo dnf install ./vole-0.2.0-1.x86_64.rpm # Fedora, RHEL, Rocky
```

The package installs the binary, a hardened systemd unit, and a configuration
file at `/etc/vole/vole.toml`. It has no apt or dnf repository behind it and no
signature yet, so each release page carries `SHA256SUMS`; compare it before you
install. [Packages](packaging.md) lists every path the package writes and how to
upgrade.

The deployment guides use this same file, on a machine that configures itself on
first boot: [Deploying](deploy/index.md).

## Release binary

Each release attaches a binary per architecture, beside `SHA256SUMS`:

```sh
tag=v0.2.0
base=https://rodent.software/vole/releases/$tag/artifacts
curl -LO "$base/vole-linux-amd64"
curl -LO "$base/SHA256SUMS"
sha256sum -c --ignore-missing SHA256SUMS
install -m 0755 vole-linux-amd64 ~/.local/bin/vole
```

The binary links SQLite dynamically, so the machine needs `libsqlite3.so.0`
(`libsqlite3-0` on Debian and Ubuntu, `sqlite-libs` on Fedora, RHEL, and Rocky)
built with FTS5, which is what search uses. Every distribution listed enables it.
Git must be installed as well; Vole runs the real `git` rather than
reimplementing it.

Use `vole-linux-arm64` on an ARM machine.

## Build from source

This is the path for working on Vole. It needs:

- Go 1.27.4 or newer. `go.mod` pins that toolchain, so an older `go` on your
  `PATH` fetches it on the first build instead of failing.
- A C compiler and the SQLite development headers: `libsqlite3-dev` on Debian and
  Ubuntu, `sqlite-devel` on Fedora and RHEL. Vole links SQLite dynamically, so the
  binary still needs `libsqlite3.so.0` where it runs, and the library must have
  FTS5.

```sh
git clone <repository-url>
cd vole
go build -tags libsqlite3,sqlite_fts5 -o vole ./cmd/vole
```

`-tags sqlite_fts5` asks for the FTS5 module; `-tags libsqlite3` links the system
library instead of the driver's bundled copy, which is what the packages depend
on. Leaving out `libsqlite3` gives a binary that carries its own SQLite and works
on a machine without the development package. SQLite needs cgo, so `CGO_ENABLED=0`
builds nothing useful.

## Next

[Quickstart](quickstart.md) takes an installed binary to a repository you can
clone.
