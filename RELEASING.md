# Releasing Vole

This maintainer guide describes how Vole's own binaries, packages, checksums,
and SBOM are produced. For creating a release in a repository hosted by Vole,
see [Releases](docs/releases.md). For development setup and verification, see
[DEVELOPMENT.md](DEVELOPMENT.md).

## How the release is built

`.vole/workflows/release.yaml` runs on annotated `v*` tags. It tests and scans
the tagged source, cross-compiles Linux binaries for both architectures, builds
packages with [nfpm](https://nfpm.goreleaser.com), generates an SBOM, writes
`SHA256SUMS`, and attaches the results to the tag's release.

The job requires bridge networking to download Go modules and pinned build
tools. Cross-compilation means any trusted Linux runner with the required image
can produce both architectures.

Reproduce the commands from a tagged checkout:

```sh
git switch --detach v0.2.0
go run ./cmd/vole workflow run release
```

A local workflow run checks the build in the defined container but does not
publish artifacts. The version comes from
`git describe --tags --exact-match`; an untagged checkout stops before building.
Build outputs use the tag commit time to support byte-for-byte reproduction.

## Release contents and SBOM

A Vole release includes:

- `vole-linux-amd64` and `vole-linux-arm64`;
- Debian and RPM packages for both architectures;
- `vole-<version>.sbom.cdx.json` in CycloneDX JSON;
- `SHA256SUMS` covering every attached artifact.

The SBOM lists linked Go modules, their versions and `go.sum` hashes, the Go
toolchain, and detected license evidence. One SBOM covers both architectures
because they share a module graph. It names the `go-sqlite3` binding but cannot
identify the system `libsqlite3` version installed beside the binary; query the
operating system package for that component.

To regenerate the SBOM from a tag:

```sh
go run github.com/CycloneDX/cyclonedx-gomod/cmd/cyclonedx-gomod@v1.9.0 \
  app -json -noserial -std -licenses -main cmd/vole -output SBOM.cdx.json .
```

The release workflow replaces the tool's wall-clock timestamp with the tag
commit time so rebuilding one tag produces the same SBOM.

## Package verification in CI

`.vole/workflows/verify.yaml` builds and packages one architecture on every
branch push using the same `packaging/nfpm.yaml`. Definition, path, and unit
errors therefore fail before a release tag. `scripts/check-deploy.py` also
renders and validates the cloud-init deployment files.

See [Packages and upgrades](docs/packaging.md) for the paths and systemd units
the packages install.
