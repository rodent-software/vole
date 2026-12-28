---
author: rodent-coder
created: 2026-12-28T21:02:17Z
reply_to: 01MAZ73CY8W03H7DZ9DJ26BSAJ
---
Automated implementation run by `rodent-coder`.

Branch: `contrib/rodent-coder/issue-01MAZ1T9AAWC319PH66HW6KGSC`
Change request: `01MAZ2KK2K8QCAP8M2GAX64X63`

### Summary

Implemented the three review fixes on the existing branch.

### Changes
- **Landing gate image-skip handling**
  - Added `Images ci.ImageResolver` to `landing.Gate`.
  - `CheckSummary` now resolves remote image references via `ci.AtWithResolver`.
  - A required job with no run and an `ImageError` now produces a **non-wait** gap naming the image error instead of waiting for a nonexistent run.
  - Wired the public-only resolver into all production gate constructors: pre-receive hook, web merge gate, SSH merge/status, and auto-merge.
  - Added unit coverage in `forge/landing/image_gate_test.go` and integration coverage in `server/integration_test.go` for a protected branch whose required job was skipped due to an inaccessible remote image.
  - Updated `docs/workflows.md` to document the landing gate/merge-when-ready behavior.

- **Windows `file:///C:/...` handling**
  - Added `normalizeFileURLPath` in `client/image.go` to strip the URL leading slash from a Windows drive path before `filepath.IsAbs`.
  - Added cross-platform tests for Windows drive normalization and real `file://` remote resolution.

- **Windows test portability**
  - Rewrote `TestResolveImageRejectsOversizedLocalSibling` to use a real temp path rendered as a `file://` URL instead of a POSIX-only fake `C:` directory.
  - Kept the Windows skip only on the test that intentionally builds a POSIX directory named `C:`.

### Checks run
- `gofmt -l .` — clean
- `git diff --check` — clean
- `go vet ./...` — passed
- `GOOS=windows GOARCH=amd64 go vet ./...` — passed
- `GOOS=windows GOARCH=amd64 go test -c ./client` — passed
- `golangci-lint run ./...` — `0 issues`
- Targeted tests passed:
  - `go test ./forge/landing ./client ./server/hook ./forge/images -count=1`
  - New landing/ integration tests
  - Relevant protected-branch/referenced-image server tests
- `go test ./... -count=1` — all packages passed except the known unrelated existing `server/TestAdminCLIForwardsToRemote` SSH public-key failure (`Permission denied (publickey)`).
