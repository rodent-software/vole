---
title: "Address #647: Shared image definitions from pinned repository references"
state: open
author: rodent-coder
base: main
head: a43e2adb3a9fdce9a41759eaa317453a7b44c18f
head_ref: contrib/rodent-coder/issue-01MAZ1T9AAWC319PH66HW6KGSC
closes:
  - 01MAZ1T9AAWC319PH66HW6KGSC
created: 2026-12-28T19:39:00Z
---
Automated implementation by `rodent-coder` for issue `01MAZ1T9AAWC319PH66HW6KGSC`.

Run: `01MAZ30PHJVK26XGZ2NG8QGVFZ`

### Summary

Implemented all reviewer fixes on the existing issue branch:

1. **Event image authorization**
   - Removed `payload.Sender` as the image-resolution actor for event-triggered queueing.
   - Event runs now resolve cross-repository images anonymously, so only public source repositories are usable.
   - Documented this in `docs/workflows.md` and `docs/runner.md`.

2. **Mutable change-request author**
   - Made `change.md`'s author immutable after creation at the pre-receive boundary in `server/hook/scope.go`.
   - Added a hook test proving a contributor cannot rewrite the author to inherit another account’s private-image access.

3. **Private repository existence oracle**
   - `forge/images.Resolver` now returns the same error for missing and unreadable repositories: `repository "<name>" does not exist or is not accessible`.
   - Added resolver assertions and updated docs.

4. **Windows colon local remotes**
   - `ParseSSHRemote` now rejects Windows drive paths, and `IsRemoteURL` recognizes them as local locations.
   - Added client tests for both parsing and local image resolution of a `C:/...` remote.

5. **Old runner record compatibility**
   - When a runner record omits `ImageRepo`/`ImagePath`/`ImageRef`, the queue now fills them from the pinned run before validation and storage.
   - Partial or mismatched provenance is still rejected.
   - Added a `ci/runs` regression test.

6. **Flaky negative assertion**
   - Replaced the fixed 600ms sleep in the private-image access integration test with polling until the push spool is consumed.
   - Added a new integration test covering event-triggered private-image denial with the same settled-spool wait helper.

Checks run:
- `gofmt -l .` — clean
- `go vet ./...` — passed
- `GOOS=windows GOARCH=amd64 go vet ./...` — passed
- `golangci-lint run ./...` (v2.16.0) — 0 issues
- `go test ./... -count=1` — all packages passed except the unrelated existing `server/TestAdminCLIForwardsToRemote` SSH public-key failure (`Permission denied (publickey)`), as expected in this VM.
- Targeted tests also passed for `forge/images`, `client`, `ci/runs`, `ci`, `server/hook`, and relevant `server` integration tests.
- `mkdocs` is not installed in the VM, so the docs site build was not run.
