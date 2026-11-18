# Releasing Vole

This maintainer guide describes how Vole's own binaries, packages, package
repositories, checksums, and SBOM are produced. For creating a release in a
repository hosted by Vole, see [Releases](docs/releases.md). For development
setup and verification, see [DEVELOPMENT.md](DEVELOPMENT.md).

## How the release is built

`.vole/workflows/release.yaml` runs on annotated `v*` tags. It tests and scans
the tagged source, cross-compiles Linux binaries for both architectures, builds
packages with [nfpm](https://nfpm.goreleaser.com), writes the apt and yum
repositories those packages need, generates an SBOM, writes `SHA256SUMS`, and
attaches the results to the tag's release.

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

To build the package repositories from packages you already have:

```sh
python3 scripts/build-package-repos.py --dist dist --version 0.2.0 \
  --epoch "$(git log -1 --format=%ct)"
```

The script writes `dist/apt/` and `dist/yum/` beside the packages. It needs
`dpkg-scanpackages` from dpkg-dev and `createrepo_c` from createrepo-c, which
both workflow images carry.

## Release contents and SBOM

A Vole release includes:

- `vole-linux-amd64` and `vole-linux-arm64`;
- Debian and RPM packages for both architectures, at the release root;
- `apt/` — a flat Debian repository: the packages, `Packages`,
  `Packages.gz`, and `Release` with checksums of both;
- `yum/` — an RPM repository: the packages and `repodata/`, including
  `repomd.xml`;
- `vole-<version>.sbom.cdx.json` in CycloneDX JSON;
- `SHA256SUMS` covering every attached file, including both repository trees.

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
commit time so rebuilding one tag produces the same SBOM. The repository
metadata is pinned the same way: `Release`, `Packages.gz`, and `repomd.xml`
carry the tag commit time, and the copied packages get that mtime so
createrepo_c records it as each package's file time.

## Publish the package repositories

Attaching the files is not enough for a package manager: the client needs a URL
that keeps working across upgrades. Vole's own release follows the `stable`
channel. After the release workflow finishes, move it to the new tag:

```sh
vole release channel set stable v0.2.0 -m "Recommended for production"
```

While the channel names a release, that release cannot be edited. Pointing the
channel at the next tag is both the publish step and what allows the old
release to change. Clients then use:

```text
https://rodent.software/vole/channels/stable/apt
https://rodent.software/vole/channels/stable/yum
```

Vole does not sign release artifacts, so these are unsigned repositories. The
`Release` and `repomd.xml` checksums detect a corrupted download, and HTTPS
authenticates the host, but neither proves who built a package. Signing the
repositories and packages is tracked in
[the signing issue](https://rodent.software/vole/issues/01M7R3T8991225YWK3SP88NS99).

## Package verification in CI

`.vole/workflows/verify.yaml` builds and packages one architecture on every
branch push using the same `packaging/nfpm.yaml`, then builds the apt and yum
metadata from those packages. Definition, path, metadata, and unit errors
therefore fail before a release tag. `scripts/check-deploy.py` also renders and
validates the cloud-init deployment files.

See [Packages and upgrades](docs/packaging.md) for the paths and systemd units
the packages install, and [Install](docs/install.md#install-from-the-package-repository)
for the client commands.
