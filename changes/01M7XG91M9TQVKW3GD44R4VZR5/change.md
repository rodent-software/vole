---
title: "Install Vole with one command from the stable channel"
state: merged
author: keenan
base: main
head: 16a8be36308947758ae81c97500f9f891be18e52
head_ref: install-one-command
closes:
  - 01M7XG0ANWCC442YMFJSMW7HCC
created: 2026-11-20T22:12:20Z
merged_base: 0d8a8c55a8fa7b31abc0c17c2e60b3011ac797f2
merged_head: a6548a5753e41f7759c904aacca2e0c589671660
merged_by: keenan
merged_at: 2026-11-20T22:22:58Z
---
## What

The install page now leads with one command:

```sh
curl -fsSL https://rodent.software/vole/channels/stable/install.sh | sudo sh
```

`packaging/install.sh` is attached to each release and served through the
existing channel. It detects `ID`/`ID_LIKE` and `uname -m`, writes the release
key and repository configuration for apt, dnf, or pacman, and then hands the
install to the package manager. Upgrades stay with `apt upgrade`, `dnf upgrade`,
or `pacman -Syu`.

The manual per-distro blocks moved under "Add the repository by hand" and are
unchanged in substance. The inspect-first path is documented next to the
one-liner.

## Trust

- The script pins the release key's SHA-256 and fingerprint and fails closed
  before writing anything. It checks the fingerprint with `gpg` when available
  and always checks the SHA-256.
- `scripts/sign-release.py` now publishes `packaging/keys/vole-release.asc`
  verbatim as `vole-release-key.asc` and `yum/RPM-GPG-KEY-vole` for the real
  release, so the pinned hash is exact and reviewable. Local `--key-file` runs
  still export their test key.
- The script only writes the key and repository and invokes the package manager;
  package and repository signature checks stay with apt, dnf, and pacman.

## Interface

`--channel`, `--version`, `--repo-only`, `--dry-run`, `--yes`, plus `--root`
and `--key` for image builds, tests, and offline use. `--root` outside `/`
implies `--repo-only`. Unsupported distributions exit nonzero with a link to the
manual steps.

## Checks

- `scripts/check-install.sh` runs in verify and release before the checksum
  step. It checks syntax, the pinned SHA-256 and fingerprint against
  `packaging/keys/vole-release.asc`, the Debian/Ubuntu, Fedora/Rocky, and Arch
  configuration paths under temporary roots, idempotency, `--version`,
  `--dry-run`, a bad key, an unsupported distribution, and an invalid channel.
- The release copies `install.sh` into `dist/` before `SHA256SUMS` is written and
  compares the published key with the committed one on a real release run.
- `vole workflow check`, `scripts/check-links.py`, and the full
  `vole workflow run verify` pass.

Real installs on Debian, Fedora, and Arch were not run in this environment; the
three family paths are covered by fixtures in one job, because a verify job uses
one image. The release image and workflow were exercised only through the
verify signature path, not a tagged release.

## Follow-ups

- A generated `yum/vole.repo` for the native two-command Fedora path.
- AUR or COPR packaging for users who prefer those channels.

closes #333
