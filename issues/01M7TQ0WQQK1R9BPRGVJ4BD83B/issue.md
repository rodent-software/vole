---
title: "Publish signed pacman repositories with each release"
state: closed
author: keenan
created: 2026-11-19T20:12:29Z
labels:
  - build
  - ci
assignees:
  - keenan
---
## Problem

Vole publishes Debian and RPM packages and signs both repositories, but Arch
Linux users have no package or repository. `nfpm` can build an Arch package, but
pacman needs more than the package file: a per-architecture repository database
(`vole.db`/`vole.files`), detached package signatures, and a signed database.
The release tree has no place for them, and the install documentation has no
Arch path.

## Proposal

Build and publish a signed pacman repository alongside apt and yum.

- Build `archlinux` packages with the same `packaging/nfpm.yaml` contents:
  `amd64` maps to `x86_64`, `arm64` to `aarch64`, and the dependency override is
  `git` and `sqlite`.
- Publish `pacman/x86_64/` and `pacman/aarch64/`, each with the package, its
  `.sig`, `vole.db`, `vole.files`, and the two database signatures. Arch
  repositories are per-architecture, so the client URL uses
  `pacman/$arch`.
- Sign the packages before `repo-add` reads them, so the database records
  `%PGPSIG%`; sign `vole.db` and `vole.files` with the existing release key.
- Make the databases reproducible: `repo-add` writes tar entry times from the
  clock, so repack the database with the tag commit time and no gzip timestamp.
- Keep the Arch install behavior in step with deb/rpm. nfpm wraps a script in
  `post_install`/`post_upgrade` functions, so the maintainer script must not end
  with `exit 0` and must be safe when sourced by pacman.
- Point `Server = …/channels/<channel>/pacman/$arch` at the channel.
- Document `pacman-key --add`/`--lsign-key`, `SigLevel = Required
  DatabaseRequired`, installation, and upgrades on Arch.
- Build the same tree in the verify workflow for one architecture.

## Acceptance criteria

- `pacman -Sy` and `pacman -Sw vole` succeed against
  `…/channels/<channel>/pacman/$arch` with `SigLevel = Required
  DatabaseRequired`, for `x86_64` and `aarch64`.
- The package's `post_install` and `post_upgrade` create the service accounts,
  `/var/lib/vole`, and `/run/vole`, and initialize the instance exactly as the
  deb/rpm scripts do.
- Rebuilding one tag produces byte-identical Arch packages, database files,
  and signatures.
- `SHA256SUMS`/`SHA256SUMS.asc` cover the pacman tree and signatures.
- The verify workflow builds and verifies the Arch package and database on
  every push.
- `docs/install.md`, `docs/packaging.md`, `docs/releases.md`, and
  `RELEASING.md` describe the layout, key import, and upgrade path.

## Out of scope

Changing the release key or the signing model. Pacman uses the same
`RELEASE_GPG_KEY` and public key as apt and yum.
