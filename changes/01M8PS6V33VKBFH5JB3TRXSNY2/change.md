---
title: "Document deploying Vole on macOS with launchd"
state: merged
author: keenan
base: main
head: 75478a9d2f27a85658aed1bf693c48ff98810ca8
head_ref: deploy-macos-docs
closes:
  - 01M7ZVFAQ5EGSXVEWRA5YWHFNV
created: 2026-11-30T17:49:25Z
merged_base: 5a418459bfce44487f332285767ee7a2ffe2280a
merged_head: 75478a9d2f27a85658aed1bf693c48ff98810ca8
merged_by: keenan
merged_at: 2026-11-30T17:55:13Z
---
Add the macOS deployment page and finish the Homebrew/launchd documentation half of #352.

## What changed

- `docs/deploy/macos.md` (new): the dedicated macOS page. It explains the two service variants (LaunchAgent via `brew services`, LaunchDaemon via a plist), the Homebrew-prefix layout (`<prefix>/etc/vole/vole.toml`, `<prefix>/var/vole`), the `_vole` service account recipe (unused system UID, no shell, no password, `NFSHomeDirectory`), a complete LaunchDaemon plist, and the honest launchd caveat: no `ProtectSystem`/`PrivateTmp`/`PrivateDevices`/`RestrictAddressFamilies`, so the service is sandboxed only by the `_vole` account and file modes.
- `docs/deploy/index.md`: cross-links to the new page from the Linux page's 'On macOS' sshd section and its 'Next' section.
- `docs/install.md`: fixes the now-stale 'there is no Homebrew formula' sentence to point at the tap, and documents the `xcode-select --install` note for the git shim.
- `mkdocs.yml` + `docs/llms.txt`: nav entry and site index for the new page.

## Verification

- `mkdocs build --strict` succeeds.
- `python3 scripts/check-links.py` passes.

The tap repo (`homebrew-tap`) already carries the formula, autobump, and README in earlier commits; this change request is the Vole-side docs that finish the issue.
