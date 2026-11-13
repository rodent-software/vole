# Releases

A Vole release is an annotated Git tag. Its message contains the release notes,
its tree contains the source, and attached files provide binaries or other
downloads. Tags, notes, and attachment pointers travel with repository history.

## Create a release

Write Markdown notes, create the tag, and push it:

```sh
vole release create v1.0.0 -F notes.md
git push --follow-tags
```

Plain Git creates the same release:

```sh
git tag -a v1.0.0 -F notes.md
git push --follow-tags
```

Use an annotated tag. A lightweight tag appears in the release list but has no
tag message or tagger and cannot carry attached files. `release create` refuses
to overwrite an existing tag.

A maintainer can instead use **Releases → New release** in the browser. Choose a
tag and target and write the notes; Vole creates an annotated tag with the
signed-in account as tagger. **Edit notes** changes an annotated tag's message
only before files are attached.

## Attach files

Push the tag first, then attach build outputs:

```sh
vole release attach v1.0.0 dist/vole-linux-amd64 dist/vole-linux-arm64
```

Vole uploads the bytes into shared storage and writes pointers to the `vole`
branch. It refuses a pointer without an uploaded object, so a published download
cannot point at a missing file. Attaching identical content again reuses the
stored object.

Download and verify a file:

```sh
curl -O https://forge.example.com/demo/releases/v1.0.0/artifacts/vole-linux-amd64
sha256sum vole-linux-amd64
```

Downloads support conditional requests, `Content-Disposition: attachment`, and
byte ranges for resuming large files. Anonymous visitors receive `404` for files
in private repositories.

## Download source archives

Each release page provides tar and gzip source downloads:

```sh
curl -O https://forge.example.com/demo/releases/v1.0.0/archive.tar
curl -OJ https://forge.example.com/demo/releases/v1.0.0/archive.tar.gz
```

Vole generates archives from the tagged tree on request and uses the tag id as
the `ETag`. Git LFS entries remain pointer files in source archives; the release
page warns when a repository uses LFS.

## Build a release in CI

A tag workflow can build and attach files with `release: true`:

```yaml
artifacts:
  - path: dist/*
    release: true
```

The workflow writes the same attachment pointers as `vole release attach`. See
[Build a release](workflows.md#build-a-release) for a complete trigger and job.

Vole's own release workflow also attaches a CycloneDX SBOM and `SHA256SUMS`
covering the packages, binaries, and SBOM. The SBOM records Go module versions,
hashes, toolchain information, and detected license evidence. It does not record
the host's system SQLite version; inspect the installed package for that
dependency.

## Immutability

After a file is attached, Vole refuses to move or delete the tag, remove a file,
or reuse a file name for different bytes. You can add another file without
changing existing downloads. An admin repair is recorded in `data/audit.log`.

Release pointers participate in storage reachability, so `vole admin gc` retains
their objects. Treat a release as permanent before publishing it.

## Next

- [Install](install.md) — download and verify Vole's own release artifacts.
- [Packages and upgrades](packaging.md) — inspect Vole's package and SBOM build.
- [Workflows](workflows.md#build-a-release) — automate releases from annotated
  tags.
