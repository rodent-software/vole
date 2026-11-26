---
author: keenan
created: 2026-11-26T01:29:19Z
reply_to: ""
---
APFS audit done on an Apple Silicon Mac, with `go test ./...` actually executing
on macOS (not just `GOOS=darwin go vet`). Three platform-specific test failures
were uncovered and fixed, plus the audit findings:

**Failures CI cannot see (fixed):**
- `server/secret_test.go`: the step ran through the fake runtime, which executes on
  the host shell. macOS/BSD `wc -l` pads its output to seven columns (`       1`),
  where Linux busybox `wc -l` does not. The assertion is now padding-independent.
- `cmd/vole/workflowrun_test.go`: the cache test set `XDG_CACHE_HOME`, which
  `os.UserCacheDir` honours on Linux but ignores on macOS. The test now overrides
  `HOME` (respected on both) and asks `os.UserCacheDir` for the real base.
- `internal/sshwire/sshwire_test.go`: `t.TempDir()` names its directory after the
  test, pushing the Unix socket path past macOS's 103-byte limit. The listener now
  uses a short nameless `os.MkdirTemp` directory.

**APFS differences:**
- Case-insensitive paths: no impact. Object storage is keyed by content hash and
  metadata by ULID, never by case-sensitive filenames, so two files differing only
  in case cannot collide in Vole's own storage.
- `core/lfs/lfs.go` `os.Link`: safe by construction. The source and destination are
  both under `Store.Root` (one tree, one volume), so the same-volume assumption
  holds on APFS.
- `/private` symlink (`/tmp` → `/private/tmp`): no impact. No path is compared by
  its absolute name after provisioning; the code uses filepaths that stay inside a
  config-given root and compares relative paths.
