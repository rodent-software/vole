---
title: "Publish signed pacman repositories with each release"
state: merged
author: keenan
base: main
head: fbdb3818bc53560d022234c741c539e59c82bc41
head_ref: release/pacman
closes:
  - 01M7TQ0WQQK1R9BPRGVJ4BD83B
created: 2026-11-19T20:24:32Z
merged_base: fd86ba8724bebdec0a15ef19141138de8d3d79b4
merged_head: fbdb3818bc53560d022234c741c539e59c82bc41
merged_by: keenan
merged_at: 2026-11-20T17:39:59Z
---
## What this changes

Vole now publishes a signed Arch Linux repository alongside apt and yum.

- `packaging/nfpm.yaml` builds an `archlinux` package from the same contents:
  `amd64` maps to `x86_64`, `arm64` to `aarch64`, and the dependency override is
  `git` and `sqlite`. The packager is set, and the maintainer script is also the
  `post_upgrade` body.
- `packaging/scripts/postinstall.sh` no longer ends with `exit 0`. nfpm wraps
  the same file in `post_install` and `post_upgrade` functions in `.INSTALL`;
  exiting would end pacman's script shell.
- `scripts/build-package-repos.py` writes `pacman/<arch>/` for each
  architecture: the package, its `.sig`, `vole.db`, `vole.files`, and the two
  database signatures. Arch repositories are per-architecture, so the client
  URL is `pacman/$arch`.
- `repo-add` writes database entry times from the clock, so the script repacks
  `vole.db` and `vole.files` with the tag commit time, no owner names, sorted
  entries, and no gzip timestamp. A rebuild is byte-identical.
- `scripts/sign-release.py` signs Arch packages as detached `.sig` files before
  `repo-add` reads them, so the database records `%PGPSIG%`, then signs
  `vole.db` and `vole.files`. It refuses to sign a database whose packages lack
  signatures.
- An unsigned local run still builds a pacman tree (no `.sig`), but a pushed
  release signs the packages first.
- Arch `pkgver` cannot carry a semver hyphen. The workflow passes `0.1.0rc2` to
  the Arch packager where Debian and RPM receive `0.1.0-rc2`; the package is
  `vole-0.1.0rc2-1-x86_64.pkg.tar.zst`.
- Both workflow images gain `pacman-package-manager`, `makepkg`,
  `libarchive-tools`, and `zstd`.
- `docs/install.md` documents `pacman-key --add`/`--lsign-key`, the `$arch`
  server URL, `SigLevel = Required DatabaseRequired`, installation, and
  upgrades. `docs/packaging.md`, `docs/releases.md`, and `RELEASING.md` cover
  the layout, signatures, reproducibility, and CI.

## Verification

- `./vole workflow run verify` — passed, including building the Arch package,
  `repo-add`, signing, and verifying `vole.db`/`vole.files` and the package
  `.sig` with the exported public key.
- `./vole workflow run release` on a temporary local tag with the real release
  key — built both architectures, signed the Arch packages and databases, and
  passed the committed-key check. Nothing was published.
- Determinism: two independent builds of the same 9.9.9 tree produced identical
  hashes for every package, `.sig`, `vole.db`, `vole.files`, and the checksum
  list.
- Arch Linux client against the signed tree with the real key:
  `pacman-key --add` + `--lsign-key`, `SigLevel = Required DatabaseRequired`,
  `pacman -Syu vole` verified the database and package signatures, installed the
  package, and ran `post_install`. It created the `vole` and `git` accounts,
  `/var/lib/vole`, `/run/vole`, and initialized the config.
- Prerelease packages: `0.1.0-rc2` produced `0.1.0rc2-1` in the pacman database
  and filename, with the binary still reporting `0.1.0-rc2`.
- Apt and yum remain unchanged; the full verify workflow exercises both.

Closes #327.
