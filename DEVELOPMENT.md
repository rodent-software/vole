# Developing Vole

## Build

```sh
go build -tags libsqlite3,sqlite_fts5 -o vole ./cmd/vole
```

That needs a C compiler, the SQLite development headers, and a `go` new enough for
`go.mod`; [Install § Build from source](docs/install.md#build-from-source) lists
them and explains the two build tags.

## Test

```sh
go test -tags sqlite_fts5 ./...
```

## Documentation

```sh
python3 -m venv .venv-docs
. .venv-docs/bin/activate
pip install -r requirements.txt
mkdocs build --strict
```

The site is written to `dist/site`, which `vole pages deploy dist/site`
publishes. `mkdocs serve` rebuilds it while you edit. The theme in `docs-theme/`
uses the same Everforest dark/medium palette and fonts as the forge, so a docs
change does not need a separate visual language.

## Before you push

```sh
vole workflow run verify
```

`verify` is everything CI runs: formatting, vet, build, the license and
vulnerability scans, the packages, the deployment files, Markdown links, the
documentation build, and the tests. Its steps live in
[`.vole/workflows/verify.yaml`](.vole/workflows/verify.yaml), so a local run and a
pushed run execute the same commands in the same image. That means it needs a
container runtime (Docker, Podman, or nerdctl) rather than the tools on your
`PATH`, and network access for module downloads: the job declares
`network: bridge`, so the runner that takes it is started with
`--container-network bridge`, and a local run defaults to the same network.

## Using Vole as a library

Vole is also a Go library. See
[Architecture § Using Vole as a library](docs/architecture.md#using-vole-as-a-library).
