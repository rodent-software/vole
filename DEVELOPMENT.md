# Developing Vole

This guide takes you from a source checkout to a working build, local tests, and
a throwaway development instance. For the issue and review workflow, read
[CONTRIBUTING.md](CONTRIBUTING.md).

## Prerequisites

You need:

- **Go with toolchain management.** `go.mod` selects Go 1.27.4 and downloads
  that toolchain when needed.
- **No C compiler.** SQLite is compiled in through a pure-Go driver, so the
  build is static and needs only the Go toolchain. That is what lets the release
  cross-compile Linux and macOS binaries on Linux.
- **Git and the OpenSSH client.** The test suite invokes Git and `ssh`.
- **Python 3** for the documentation and deployment checks.
- **Paca** to run the complete verification workflow in a VM, with its Linux
  guest assets and virtiofsd on a Linux host.

The resulting binary is static: it needs Git and nothing else at run time.

## Build Vole

Install the binary; do not keep a second copy in the checkout. One `vole` on your
`PATH` serves both development and forge operations, and `vole version` says
which build it is.

Clone the repository, then install it from its root:

```sh
git clone <repository-url>
cd vole
go install ./cmd/vole
vole version
```

`go install` writes to `$(go env GOPATH)/bin`, so put that directory on your
`PATH` if it is not there already. A build from the source tree prints the
version of the last release with the revision it was built from:

```text
0.2.0-devel+4f8a3da
```

A package or release build prints only the tag it was stamped with, so the
output tells you whether the command you are running is the build from this
checkout or an installed release. `4f8a3da.dirty` marks a build from a checkout
with uncommitted changes. Re-run `go install` after changing code.

The release build uses the same command, with no tags and with cgo off, so a
binary built here behaves like a packaged one. [Install](docs/install.md#build-from-source)
covers other ways to get `vole`.

## Run tests

Run the complete test suite:

```sh
CGO_ENABLED=0 go test ./...
```

Run one package or test while iterating:

```sh
go test ./server/web
go test -run '^TestDevLogin' ./server/web
```

Add regression tests with the code they cover. Run the race-enabled suite before
pushing; the commands are under [Run individual checks](#run-individual-checks).
The suite records statement coverage and the verify workflow enforces a floor
through `scripts/check-coverage.py`; new code should bring tests with it rather
than lowering the floor. The same workflow runs the portable tests natively on
macOS arm64 and the Windows-specific suites on Windows amd64, so platform code
is exercised on every change request rather than only cross-compiled.

## Run a throwaway instance

Use a temporary instance to exercise the server and web interface without
touching a real Vole installation. Keep these commands in the same shell so the
environment variables remain set.

1. Create an instance, an account, and a private repository:

   ```sh
   export VOLE_DEV="$(mktemp -d)"
   vole admin init --dir "$VOLE_DEV"
   export VOLE_CONFIG="$VOLE_DEV/vole.toml"
   vole admin account create dev
   vole admin repo create playground
   vole admin acl set-role playground dev admin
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
   vole serve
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

After changing server code, stop the server, run `go install` again, and start it
again. Configuration discovery and listener settings are documented in
[Configuration](docs/configuration.md).

## Navigate the code

`cmd/vole` is the command-line front end. The reusable packages implement
administration, metadata, CI, storage, clients, and network servers.
[Architecture § Using Vole as a library](ARCHITECTURE.md#using-vole-as-a-library)
contains the package map, and the rest of that page explains the trust and
storage models.

Keep command parsing and user-facing output in `cmd/vole`; put logic shared by
multiple callers in the appropriate library package.

## Update documentation

The user and operator documentation is a MkDocs site rendered from `docs/`
into `dist/site`, which `vole pages deploy dist/site` publishes as a snapshot.
Keep contributor-only material in root-level guides such as this document,
`ARCHITECTURE.md`, and `RELEASING.md`, not in the published site. Build the site
the way the verify workflow does before you rely on the rendered result:

```sh
python3 -m venv .venv-docs
. .venv-docs/bin/activate
pip install -r requirements.txt
mkdocs build --strict
```

`mkdocs serve` rebuilds the site while you edit. Its navigation is the `nav`
list in `mkdocs.yml`, so a new page needs an entry there as well as a link. The
Rodent MkDocs theme package, pinned in `requirements.txt`, uses the standard
Vole palette and fonts as the forge, so a docs change does not need a separate
visual language. Site-specific branding and metadata are configured under
`theme` in `mkdocs.yml`.

Python-Markdown only recognizes a fenced block whose opening fence starts at the
left margin. A fence indented under a list item is read as inline code, so give a
procedure's steps headings, as `docs/quickstart.md` does, instead of nesting a
fence inside an ordered list.

Check relative Markdown links after editing documentation:

```sh
python3 scripts/check-links.py
```

`docs/cli.md` is generated from the command definitions. Do not edit it by hand.
After changing command help or options, regenerate it from the source:

```sh
vole help --markdown > docs/cli.md
```

Include the regenerated reference in the same change as the command change. The
verify workflow fails when the file differs from the generated output.

The rules `vole guide` prints live in `cmd/vole/guide.go`. `docs/llms.txt` is the
index an LLM reads at the site root; it is written by hand, so give it an entry
when a page joins `nav` in `mkdocs.yml`.

## Before you push

Validate workflow definitions, then run the complete verification workflow:

```sh
vole workflow check
vole workflow run verify
```

`verify` runs formatting, vet, golangci-lint, build, license and vulnerability
scans, the installer and deployment-file checks, Markdown link checks, the
generated CLI-reference check, the documentation build, and the race test suite
with its coverage floor. The
release build, packages, repository metadata, and signatures are release-path
work: they run on a tag, and a maintainer checks them by hand with
`vole workflow run release` on a tagged checkout (see [RELEASING.md](RELEASING.md)).
Its steps live in
[`.vole/workflows/verify.yaml`](.vole/workflows/verify.yaml), and the image it
runs in, a Pacafile, is
[`.vole/images/verify.yaml`](.vole/images/verify.yaml).

A local run needs Paca, its Linux guest assets, and network access for module and
scanner downloads. It executes in the workflow image in a VM rather than using the
tools on your `PATH`, so a local run and CI execute the same commands.

### Run individual checks

When iterating, or when Paca is not available, run the checks relevant to your
change:

```sh
gofmt -l .
CGO_ENABLED=0 go vet ./...
golangci-lint run ./...
CGO_ENABLED=0 go build ./...
# The race runtime itself needs cgo; the code under test does not.
CGO_ENABLED=1 go test -race -count=1 -covermode=atomic \
  -coverprofile="${TMPDIR:-/tmp}/vole-coverage.out" ./...
python3 scripts/check-coverage.py "${TMPDIR:-/tmp}/vole-coverage.out" 68.5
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
go test -run '^$' -fuzz '^FuzzSplitCommand$' -fuzztime=60s ./server/ssh
```

When a fuzz run finds a failure, Go writes the input under
`testdata/fuzz/<FuzzName>/`. Commit that input with the fix so it becomes a
regression test.

## Load test the server

The load harness starts a real server on loopback with temporary state and
drives selected routes concurrently. Use it to compare a change or find a
route's limit; do not treat loopback results as production capacity predictions.
The `load` build tag keeps the harness out of ordinary tests and the verify
workflow.

Measure every route for five seconds with four workers:

```sh
VOLE_LOAD_SCENARIO=all VOLE_LOAD_CONCURRENCY=4 VOLE_LOAD_DURATION=5s \
  go test -tags load -run '^TestLoad$' -v ./server
```

Measure clones with sixteen workers for thirty seconds:

```sh
VOLE_LOAD_SCENARIO=clone VOLE_LOAD_CONCURRENCY=16 VOLE_LOAD_DURATION=30s \
  go test -tags load -run '^TestLoad$' -v ./server
```

`load` is the only tag these commands need. Put it on the command line because
`-tags` replaces tag settings inherited through `GOFLAGS`.

| Variable | Default | Values |
|---|---|---|
| `VOLE_LOAD_SCENARIO` | `clone` | `all` or one scenario name below |
| `VOLE_LOAD_CONCURRENCY` | `4` | Number of parallel workers |
| `VOLE_LOAD_DURATION` | `10s` | Duration each worker keeps issuing requests |

Scenario names:

```text
clone             clone-large       blob-small        blob-limit
raw-small         raw-limit         raw-range         overview
tree              commits           compare           change
issue             activity          instance-activity home
search-code       search-find       artifact          artifact-range
site              comment
```

`comment` is the only write scenario. It exercises serialized metadata-branch
updates; use it after changing issue, review, or other metadata write paths.

The harness seeds:

- `demo`: 300 commits, files at several sizes, an issue with five comments, a
  change with a 4000-line diff and review records, a release artifact, and a
  `pages` site;
- `small`: 50 commits and small files for quick clones;
- `large`: 3000 commits and one 16 MiB incompressible blob.

It builds the `demo` and `large` indexes before measurement. Clone workers use
distinct forwarded client addresses so the global HTTP concurrency limit, rather
than the per-client limit, is the one under test. Requests beyond the configured
limit should produce `503` with `Retry-After`.

Each scenario reports request count, throughput, p50/p90/p99 latency, HTTP
statuses, failures, and peaks for process RSS, file descriptors, goroutines, and
Git child processes. Interpret the measurements with these limits:

- RSS and goroutines include the in-process harness and clients.
- Loopback excludes network latency and TLS cost.
- The warm-up covers index construction, not every application cache.
- Range scenarios expect `206` and only the requested bytes.
- Throughput for the serialized `comment` scenario should remain bounded as
  concurrency rises; investigate rising errors or collapsing throughput.

Scenarios live in `server/load_test.go`. Add a scenario name and step function;
workers call that function until the duration expires. The file provides shared
fixtures, resource sampling, and reporting.

## Release Vole

[RELEASING.md](RELEASING.md) describes the release workflow, package builds,
checksums, SBOM, and reproducibility checks for Vole's own releases.

## Use Vole as a library

You can build tools that talk to an instance or embed parts of Vole without
running the command. See
[Architecture § Using Vole as a library](ARCHITECTURE.md#using-vole-as-a-library).
