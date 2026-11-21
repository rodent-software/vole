---
author: keenan
created: 2026-11-21T20:52:26Z
reply_to: ""
---
Reworked after review: this is now two rendered files, not a command.

The branch is force-pushed once, so the head is a single commit against `main`; the earlier revision also carried #357's commit because it was cut from that branch, and that is gone.

Why the change: the command only filled in one directive (`AuthorizedKeysCommandUser`) and some paths in comments — the Match block is identical on both platforms. It added permanent CLI surface (help, docs/cli.md, tests) for something a person runs once per machine, it had to guess when the config was not loaded (the `/run` → `/usr/local/var` substitution was the tell), and it moved the reviewable artifact from a committed file to runtime output. Two committed files cost less and keep the existing "shipped file compared by a test" arrangement.

What landed instead:

- `packaging/sshd/vole-linux.conf` (renamed from `vole.conf`; the package still installs it at `/usr/share/vole/sshd/vole.conf`, so a Debian host sees no change) and `packaging/sshd/vole-darwin.conf`.
- `sshdconfig.Options` carries the platform, destination, service account, shell, and socket; `LinuxDefaults()`/`DarwinDefaults()` give the paths. `Render` branches only in the header.
- The `-update` test rewrites and compares both files, and `sshd -T` checks both on a host that has sshd — the directives are identical, so Linux sshd validates the macOS file too.
- The release publishes the macOS file as `vole-darwin-sshd.conf` beside `install.sh`, so `SHA256SUMS` covers it and the channel URL serves it. `docs/deploy/index.md` gains the macOS steps.

`vole workflow run verify` passes on the reworked head. (One earlier run failed in `core/git`'s archive test after 600s; it passed on a rerun and the package is untouched here.)
