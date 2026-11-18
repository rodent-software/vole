---
title: "Publish apt and yum repositories with each release"
state: merged
author: keenan
base: main
head: 58ac37e09659ddf240a40229ca02ece02c7b1aca
head_ref: release/package-repos
closes:
  - 01M7R3HZ0J0RMBJM3AXTVF2TJM
created: 2026-11-18T20:03:26Z
merged_base: eee732ec55a9f83b9f0a0268671206f84cb28d0c
merged_head: 58ac37e09659ddf240a40229ca02ece02c7b1aca
merged_by: keenan
merged_at: 2026-11-18T21:42:50Z
---
## What this changes

A release can now be installed and upgraded with the distribution's package
manager. The release workflow builds two repository trees from the packages it
already produces and attaches them inside the release:

- `apt/` — the four packages plus `Packages`, `Packages.gz`, and a `Release`
  file carrying MD5, SHA1, and SHA256 sums of both. This is a flat Debian
  repository, pointed at with `deb [trusted=yes] <channel>/apt ./`.
- `yum/` — the four packages plus `repodata/` from `createrepo_c`, pointed at
  with `baseurl=<channel>/yum/`.

The artifact declaration is now the `dist` directory, so the release root keeps
the binaries, SBOM, and `SHA256SUMS` beside the two trees. The checksum step
walks the tree instead of naming extensions, so the metadata is covered too.

`scripts/build-package-repos.py` writes the trees. It sorts `Packages` stanzas
(dpkg-scanpackages emits directory order), writes `Packages.gz` with no clock or
filename in the header, pins `Release`'s `Date` and `repomd.xml`'s revision and
timestamps to the tag commit time, and sets the copied packages' mtimes so
createrepo_c records the tag time as each file time. Rebuilding one tag
therefore rebuilds the metadata byte for byte.

The verify workflow runs the same script for one architecture on every push, so
a broken `Packages`/`Release`/`repomd.xml` fails before a tag is created. Both
images gain `dpkg-dev`, `createrepo-c`, and `rpm-common` (the rpmrc librpm
expects, so the release log carries no spurious error).

Documentation:

- `docs/install.md` gains the apt and dnf source lines, the upgrade commands,
  the public-repository requirement, version pinning, and what the unsigned
  repository does and does not prove.
- `docs/packaging.md` describes the layout and the channel-driven upgrade.
- `docs/releases.md` points the channel section at the published layouts.
- `RELEASING.md` lists the new contents, the reproducible metadata, and the
  `vole release channel set stable ...` publish step.

## Publishing

After this lands, tagging `v0.2.0` runs the release workflow and attaches the
trees. Moving the channel is the publish step:

```sh
vole release channel set stable v0.2.0 -m "Recommended for production"
```

Clients then use
`https://rodent.software/vole/channels/stable/apt` and
`https://rodent.software/vole/channels/stable/yum`.

## Verification

- `./vole workflow check` — 3 workflows ok.
- `./vole workflow run verify` — passed, including the new
  `package repositories` step.
- `./vole workflow run release` on a temporary annotated tag
  (`v0.0.0-test`, deleted afterwards, nothing published) — passed the whole
  release path, including the prerelease version normalization and both
  architectures.
- Against the generated trees served over HTTP: `apt-get update` and
  `apt-get install --download-only vole` on Debian bookworm; `dnf makecache`
  and `dnf install --download-only vole` on Rocky 9. Both resolved `git` and the
  SQLite runtime library.
- Built the metadata twice in a container and compared hashes of every file:
  byte-identical.

## Out of scope

Signing. The repositories are unsigned, matching the existing release artifacts;
the docs say so and the `Release`/`repomd.xml` checksums still detect corruption.
Signing is tracked in
[the signing issue](https://rodent.software/vole/issues/01M7R3T8991225YWK3SP88NS99)
and is not part of this change.
