---
title: "Install Vole with one command from the stable channel"
state: closed
author: keenan
created: 2026-11-20T22:07:34Z
assignees:
  - keenan
---
## Why

Publishing signed apt, yum, and pacman repositories made *upgrades* one command,
but the first install is still four or five commands because each package
manager needs a one-time trust bootstrap:

- apt has no way to fetch or trust a key from a URL, so the key, the
  `signed-by` source line, and `apt update` are separate steps.
- pacman requires an explicit `pacman-key --add` and `--lsign-key` before it
  will trust `vole.db` or a package.
- dnf could use a `.repo` file with `gpgkey=`, but even that is two commands.

The result is that the install page opens with three different blocks of
copy-paste, and the simplest supported path is still a manual sequence.

## Proposal

Ship `packaging/install.sh` as a release artifact and serve it through the
channel that already exists. It detects `ID`/`ID_LIKE` and `uname -m`, installs
the release key and repository configuration for the matching family, and then
calls the distro's package manager. The documented install becomes:

```sh
curl -fsSL https://rodent.software/vole/channels/stable/install.sh | sudo sh
```

and the inspect-first variant:

```sh
curl -fsSLO https://rodent.software/vole/channels/stable/install.sh && sudo sh install.sh
```

Afterwards upgrades stay `apt upgrade`, `dnf upgrade`, or `pacman -Syu`, because
the script writes ordinary repository configuration rather than installing the
package itself.

### Trust model

Piping a script into `sudo sh` gives the host root before any signature check.
The script must limit that exposure:

- Pin the release key's SHA-256 **and** fingerprint in the script and fail closed
  on a mismatch before writing anything. A compromised artifact host cannot
  swap the signing key.
- Do no custom installation: write the key, the repo file, and call
  `apt-get`/`dnf`/`pacman`. Signature verification stays with the package
  manager.
- Keep the download, inspect, then run path prominent in the docs, and keep the
  manual per-distro steps as the verifiable path.

### Interface

- `--channel <name>` (default `stable`)
- `--version <tag>` (pin a release instead of following the channel)
- `--repo-only` (configure trust and the repository, do not install)
- `--dry-run` (print the detected family, paths, and install command)
- `--yes` (accepted for non-interactive callers)
- `--root <dir>` and `--key <file>` so the script can be tested without root or
  network; `--root` outside `/` implies `--repo-only`
- Unknown distributions fail with a pointer to the manual steps rather than
  guessing

The script is copied into `dist/` before `SHA256SUMS` is generated, so it is
covered by the signed checksum list and attached to the release.

## Scope

- [ ] Add `packaging/install.sh` (POSIX sh, idempotent) and its pinned key
      constants.
- [ ] Add `scripts/check-install.sh` covering syntax, key/fingerprint
      consistency with `packaging/keys/vole-release.asc`, `--dry-run`, and the
      apt, dnf, and pacman configuration paths under a temporary root.
- [ ] Wire the script and the check into `.vole/workflows/release.yaml` and
      `.vole/workflows/verify.yaml` before the checksum step.
- [ ] Rewrite `docs/install.md` to lead with the one-command install, move the
      per-distro blocks under "Add the repository by hand", and document the
      inspect-first variant and flags.
- [ ] Update `docs/packaging.md` and `RELEASING.md` for the script's trust
      anchor and the channel URL.

## Acceptance criteria

- On Debian/Ubuntu, Fedora/RHEL/Rocky, and Arch, the one-liner installs Vole and
  leaves repository configuration that upgrades through the package manager.
- Re-running the script changes nothing and does not duplicate source entries.
- A key whose SHA-256 or fingerprint does not match the pinned values is
  rejected before any file is written.
- An unsupported distribution fails with a nonzero exit and a clear message.
- The release attaches `install.sh`, and `SHA256SUMS` covers it.
- The manual per-distro commands remain documented and still work.

## Follow-ups (not this change)

- A generated `yum/vole.repo` for the native two-command Fedora path.
- AUR or COPR packaging for users who prefer those channels.
