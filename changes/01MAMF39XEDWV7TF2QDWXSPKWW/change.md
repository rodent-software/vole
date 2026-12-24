---
title: "Restore executable bits for Linux jobs on Windows hosts"
state: merged
author: keenan
base: main
head: 70f26ffeb4cbba93f46f3194a76a0513906f8d13
head_ref: fix/windows-executable-bits
created: 2026-12-24T16:45:39Z
merged_base: f1b3ae0d0108636fb9f55c6ac065493d80a36363
merged_head: 70f26ffeb4cbba93f46f3194a76a0513906f8d13
merged_by: keenan
merged_at: 2026-12-24T16:53:50Z
---
## Summary

Fixes Linux guest jobs on Windows hosts failing with `Permission denied` when a step executes a repository script (for example `./scripts/build-release.sh`).

Windows has no executable bit on disk, so `paca cp`'s directory tar into a Linux guest writes every file without execute permission even though Git's index still records mode `100755`. After copy-in on a Windows host, Vole now reads executable paths from the checkout's Git index with `git ls-files --stage -z` and runs `chmod 0755` for them inside the guest before any step starts. Paths are shell-quoted, prefixed with `./`, and batched to stay below the Windows command-line limit.

## Changes

- Add `shouldRestoreExecutableBits(hostOS, guestOS)` and post-copy mode restoration in the Paca executor.
- Add `ci/execute/paca/execbits.go` for reading the Git index and building the guest chmod commands.
- Add unit tests for mode parsing, quoting/batching, and restoring modes from a real Git index.

## Verification

- `go test ./...`, `go vet ./...`, `scripts/check-install.sh`, `scripts/check-links.py`, and `vole workflow check`.
- End-to-end on the Windows runner host (`rodent-2`): a fresh Linux checkout with `scripts/build-release.sh` marked `100755` in Git and non-executable on NTFS was copied into a prepared Linux guest:
  - the current `v0.4.0` binary failed the check `test -x scripts/build-release.sh`;
  - a Windows build of this branch passed, with executable scripts runnable and non-executable files left alone.

The Windows runner currently advertises only `windows/amd64` while its installed binary is v0.4.0; after this fix lands in a release, it can advertise `linux/amd64` again.
