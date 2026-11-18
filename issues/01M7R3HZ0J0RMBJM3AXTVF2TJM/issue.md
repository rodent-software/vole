---
title: "Publish apt and yum repositories with each release"
state: closed
author: keenan
created: 2026-11-18T19:53:48Z
labels:
  - build
  - ci
assignees:
  - keenan
---
## Problem

A release can carry files in a directory tree and a channel can give one URL
that follows the newest release, but Vole's own releases publish only loose
`.deb` and `.rpm` files. Neither apt nor dnf can use those: apt needs a flat
repository (`Packages`, `Packages.gz`, `Release`) and dnf needs `repodata/`.
So installing or upgrading Vole with a package manager still means downloading
a filename by hand, and a channel URL has nothing to point a package manager at.

## Proposal

Build the repositories in the release workflow and publish them inside the
release tree:

- `apt/` — the four Vole packages plus `Packages`, `Packages.gz`, and a
  `Release` file with checksums, laid out as a flat Debian repository.
- `yum/` — the four Vole packages plus `repodata/` from `createrepo_c`.
- Attach `dist` as a directory so the release root keeps the binaries, SBOM,
  and `SHA256SUMS` beside `apt/` and `yum/`.
- Point the clients at `/<repo>/channels/<channel>/apt` and
  `/<repo>/channels/<channel>/yum`, so moving the channel is the publish step.
- Cover the repository metadata in `SHA256SUMS`.
- Build the same metadata in the verify workflow for one architecture so a
  broken configuration fails on a push, not on an unrepublishable tag.
- Document installation and upgrades from the channel on Debian, Ubuntu,
  Fedora, RHEL, and Rocky.

## Acceptance criteria

- `apt-get update` followed by `apt-get install vole` succeeds against
  `…/channels/<channel>/apt` on Debian and Ubuntu, for `amd64` and `arm64`.
- `dnf install vole` succeeds against `…/channels/<channel>/yum` on Fedora,
  RHEL, or Rocky, for `x86_64` and `aarch64`.
- Rebuilding one tag produces byte-identical `Packages`, `Packages.gz`,
  `Release`, and `repodata/` files: timestamps come from the tag commit.
- `SHA256SUMS` covers every attached file, including the repository metadata.
- `vole workflow run verify` builds the repository layout on every push.
- `docs/install.md`, `docs/packaging.md`, `docs/releases.md`, and
  `RELEASING.md` describe the layout, the channel URL, and the upgrade path.

## Out of scope

Signing. Vole does not currently sign release artifacts, so the repository
will be documented as unsigned (`[trusted=yes]`, `gpgcheck=0`). Signing the
repository and packages is a separate change; the `Release` file still carries
checksums so corruption is detected, and TLS still authenticates the host.
