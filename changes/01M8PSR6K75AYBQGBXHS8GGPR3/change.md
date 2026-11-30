---
title: "Add vole ssh-config and finish the macOS sshd front door"
state: merged
author: keenan
base: main
head: 014569126b8ffc3e78242d32228e3e8ea9014db3
head_ref: macos-ssh-frontdoor
closes:
  - 01M7ZVFMWA8MRQA26E7KW3QE78
created: 2026-11-30T17:58:54Z
merged_base: 75478a9d2f27a85658aed1bf693c48ff98810ca8
merged_head: 014569126b8ffc3e78242d32228e3e8ea9014db3
merged_by: keenan
merged_at: 2026-11-30T18:54:10Z
---
Add the `vole ssh-config` renderer and the end-to-end macOS sshd front-door procedure.\n\n## What changed\n\n- `cmd/vole/sshconfig.go`: a new `ssh-config` command that renders the sshd drop-in via `internal/sshdconfig.Render`. It defaults `--platform` to the host (so `--platform darwin` selects the macOS commands) and accepts `--user`, `--service-user`, `--shell`, `--socket`, `--destination`, `--vole`, and `--config` overrides so the rendered file names the real binary, config, and ssh_user.\n- `cmd/vole/sshconfig_test.go`: platform selection, host defaulting, override application, and bad-platform rejection.\n- `docs/deploy/index.md`: rewrites the macOS front-door section end to end — render with `ssh-config`, enable Remote Login, install the `ssh-shell` wrapper, create the forced-command account with `sysadminctl`, and the socket-directory group decision (one shared group with setgid, so the 0660 socket is reachable by both accounts).\n- `docs/cli.md`: regenerated for the new command.\n\n## Verification\n\n- `go test ./cmd/vole ./internal/sshdconfig` passes.\n- `mkdocs build --strict` and `python3 scripts/check-links.py` pass.\n- The CLI-generated darwin drop-in is accepted by this Mac's `/usr/sbin/sshd -T -f`, and all Match directives (authorizedkeysfile none, permittty no, disableforwarding yes, passwordauthentication no, ...) are applied. The existing `internal/sshdconfig.TestSshdAcceptsTheDropIn` also passes on this Mac.\n\nNote: the release still ships `packaging/sshd/vole-darwin.conf`; `ssh-config` renders the same file with overridable paths, which is what a Homebrew install needs.
