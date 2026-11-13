# Developing Vole

This guide takes you from a source checkout to a working build, local tests, and
a throwaway development instance. For the issue and review workflow, read
[CONTRIBUTING.md](CONTRIBUTING.md).

## Prerequisites

You need:

- **Go with toolchain management.** `go.mod` selects Go 1.27.4 and downloads
  that toolchain when needed.
- **A C compiler and SQLite development headers.** Install `libsqlite3-dev` on
  Debian or Ubuntu, or `sqlite-devel` on Fedora or RHEL. Vole links SQLite
  dynamically and requires FTS5 for global search; those distribution packages
  provide both.
- **Git and the OpenSSH client.** The test suite invokes Git and `ssh`.
- **Python 3** for the documentation and deployment checks.
- **Optional: Docker, Podman, or nerdctl** to run the complete verification
  workflow in its container image.

The resulting binary needs `libsqlite3.so.0` on the machine that runs it.

## Build Vole

Clone the repository, then build from its root:

```sh
git clone <repository-url>
cd vole
go build -tags libsqlite3,sqlite_fts5 -o vole ./cmd/vole
./vole version
```

A source build without version linker flags prints:

```text
0.2.0
```

The `libsqlite3` tag links the system SQLite library instead of the driver's
bundled copy. The `sqlite_fts5` tag enables full-text search. The release build
uses the same tags; [Install](docs/install.md#build-from-source) covers other
ways to get `vole`.

## Run tests

Run the complete test suite with the same SQLite tags as the build:

```sh
CGO_ENABLED=1 go test -tags libsqlite3,sqlite_fts5 ./...
```

Run one package or test while iterating:

```sh
CGO_ENABLED=1 go test -tags libsqlite3,sqlite_fts5 ./server/web
CGO_ENABLED=1 go test -tags libsqlite3,sqlite_fts5 \
  -run '^TestDevLogin' ./server/web
```

Add regression tests with the code they cover. Run the race-enabled suite before
pushing; the commands are under [Run individual checks](#run-individual-checks).

## Run a throwaway instance

Use a temporary instance to exercise the server and web interface without
touching a real Vole installation. Keep these commands in the same shell so the
environment variables remain set.

1. Create an instance, an account, and a private repository:

   ```sh
   export VOLE_DEV="$(mktemp -d)"
   ./vole admin init --dir "$VOLE_DEV"
   export VOLE_CONFIG="$VOLE_DEV/vole.toml"
   ./vole admin account create dev
   ./vole admin repo create playground --owner dev
   ```

   The temporary account does not need an SSH key because the next step enables
   browser-only development login.

2. Enable development login in the temporary configuration:

   ```sh
   cat >>"$VOLE_CONFIG" <<'EOF'
   dev_only = true
   dev_login = "dev"
   EOF
   ```

   Development login signs loopback browser requests in as `dev` without a
   credential. Vole refuses this configuration on a public listener. Never copy
   these settings to a real instance.

3. Start the server:

   ```sh
   ./vole serve
   ```

   The startup log reports the default SSH listener as `127.0.0.1:2222` and the
   HTTP listener as `127.0.0.1:8080`.

   Open <http://127.0.0.1:8080/>. The home page lists `playground`, and the
   development session lets you exercise pages that require an account.

4. Stop Vole with `Ctrl+C`, then remove the temporary state:

   ```sh
   rm -rf "$VOLE_DEV"
   unset VOLE_CONFIG VOLE_DEV
   ```

After changing server code, stop the server, rebuild `./vole`, and start it
again. Configuration discovery and listener settings are documented in
[Configuration](docs/configuration.md).

## Navigate the code

`cmd/vole` is the command-line front end. The reusable packages implement
administration, metadata, CI, storage, clients, and network servers.
[Architecture § Using Vole as a library](docs/architecture.md#using-vole-as-a-library)
contains the package map, and the rest of that page explains the trust and
storage models.

Keep command parsing and user-facing output in `cmd/vole`; put logic shared by
multiple callers in the appropriate library package.

## Update documentation

The docs are a MkDocs site rendered from `docs/` into `dist/site`, which
`vole pages deploy dist/site` publishes as a snapshot. Build it the way the
verify workflow does before you rely on the rendered result:

```sh
python3 -m venv .venv-docs
. .venv-docs/bin/activate
pip install -r requirements.txt
mkdocs build --strict
```

`mkdocs serve` rebuilds the site while you edit. Its navigation is the `nav`
list in `mkdocs.yml`, so a new page needs an entry there as well as a link. The
theme in `docs-theme/` uses the same Everforest dark/medium palette and fonts as
the forge, so a docs change does not need a separate visual language.

Check relative Markdown links after editing documentation:

```sh
python3 scripts/check-links.py
```

`docs/cli.md` is generated from the command definitions. Do not edit it by hand.
After changing command help or options, regenerate it from the source:

```sh
go run -tags libsqlite3,sqlite_fts5 ./cmd/vole help --markdown > docs/cli.md
```

Include the regenerated reference in the same change as the command change. The
verify workflow fails when the file differs from the generated output.

## Before you push

Validate workflow definitions, then run the complete verification workflow:

```sh
./vole workflow check
./vole workflow run verify
```

`verify` runs formatting, vet, build, license and vulnerability scans, package
and deployment checks, Markdown link checks, the generated CLI-reference check,
the documentation build, and the race test suite. Its steps live in
[`.vole/workflows/verify.yaml`](.vole/workflows/verify.yaml), and its container
image and environment live in
[`.vole/images/verify.yaml`](.vole/images/verify.yaml).

A local run needs Docker, Podman, or nerdctl and network access for module and
scanner downloads. It executes in the workflow image rather than using the tools
on your `PATH`, so a local run and CI execute the same commands.

### Run individual checks

When iterating, or when no container runtime is available, run the checks
relevant to your change:

```sh
gofmt -l .
CGO_ENABLED=1 go vet -tags libsqlite3,sqlite_fts5 ./...
go build -tags libsqlite3,sqlite_fts5 ./...
CGO_ENABLED=1 go test -tags libsqlite3,sqlite_fts5 -race -count=1 ./...
python3 scripts/check-deploy.py
python3 scripts/check-links.py
```

`gofmt -l .` should print nothing. Format changed Go files with `gofmt -w`.

These individual commands do not replace the license, vulnerability, packaging,
documentation-build, or generated-reference steps in `verify`. If you cannot run
the complete workflow, say which checks remain unrun in your change request.

## Fuzz parsers and validators

Fuzz targets live beside the parsers and validators they exercise. Their seed
corpora run during ordinary `go test ./...`. To spend longer on one target, name
it and give it a time budget:

```sh
go test -tags libsqlite3,sqlite_fts5 -run '^$' \
  -fuzz '^FuzzSplitCommand$' -fuzztime=60s ./server/ssh
```

When a fuzz run finds a failure, Go writes the input under
`testdata/fuzz/<FuzzName>/`. Commit that input with the fix so it becomes a
regression test.

## Use Vole as a library

You can build tools that talk to an instance or embed parts of Vole without
running the command. See
[Architecture § Using Vole as a library](docs/architecture.md#using-vole-as-a-library).
