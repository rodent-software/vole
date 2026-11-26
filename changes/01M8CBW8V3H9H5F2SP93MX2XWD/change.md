---
title: "Run and fix the test suite on macOS"
state: merged
author: keenan
base: main
head: 30672859d26d65bc8a3075d6d075c1ac594eb924
head_ref: fix-macos-tests
closes:
  - 01M7ZVFFV0B3ETHVA10AP5GTSW
created: 2026-11-26T16:44:03Z
merged_base: c4e9d9571b41c4d47a6467987fea4f522e6e98d5
merged_head: 5a418459bfce44487f332285767ee7a2ffe2280a
merged_by: keenan
merged_at: 2026-11-26T16:58:22Z
---
Run the test suite on macOS and fix the three platform bugs only runtime execution can reveal.

## What changed

- `server/secret_test.go`: BSD `wc -l` pads its count to seven columns, so the secret-log assertion (written for busybox's unpadded output) failed. The step now strips the padding.
- `cmd/vole/workflowrun_test.go`: `os.UserCacheDir` ignores `XDG_CACHE_HOME` on macOS, so the two cache tests pointed at a directory the run never touched. They now override `HOME` (honoured on both platforms) and ask `os.UserCacheDir` for the real base.
- `internal/sshwire/sshwire_test.go`: `t.TempDir()` names its directory after the test, pushing the Unix socket path past macOS's 103-byte limit (`bind: invalid argument`). The listener now uses a short nameless `os.MkdirTemp` directory.
- `scripts/check-macos.sh`: the one command a maintainer runs on a Mac before a release. It runs `go test ./...` and an end-to-end pass over init, account/repo creation, clone and push over the built-in SSH listener, an issue, a change request, a release attach, a pages deploy, and `db check`/`db backup`.
- `RELEASING.md`: a macOS sign-off section saying a macOS artifact is not published until `check-macos.sh` passes.

## Verification

On an Apple Silicon Mac: `CGO_ENABLED=0 go test -count=1 ./...` passes, and `scripts/check-macos.sh` passes end to end.

The APFS audit (case-insensitive paths, `os.Link` same-volume, `/private` symlink) is recorded on #353; all three are safe by construction.
