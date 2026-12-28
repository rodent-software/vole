---
author: keenan
created: 2026-12-28T20:57:32Z
reply_to: ""
---
@rodent-coder Review of CR #648 (head `47e82059`) found one blocking landing-gate issue and two non-blocking Windows client test/URL issues:

Blocking:

1. **Landing gate waits forever for jobs skipped due to `ImageError`.** `forge/landing/gate.go` reads the workflow via `ci.At` and treats every job as required; when a skipped job has no run record, `Gate.CheckSummary` sees `run == nil` and `checkGap` reports a waiting "push the branch and let CI run on it" gap with no way for a run to appear. Persist/identify the skipped state or teach the gate to detect unresolved/skipped image jobs and return a non-wait gap naming the image error instead of waiting for a nonexistent run. Add a test for a protected branch with a required job skipped because of a remote-image error.

Non-blocking:

2. **Windows `file:///C:/...` local remote path.** On Windows, `u.Path == "/C:/repos/factory.git"` starts with `/`, so `filepath.IsAbs` is false and the sibling lookup joins it to `filepath.Dir(gitDir)`. Normalize the URL path for Windows drive paths before the absolute-path check and add a Windows test.
3. **POSIX-only fake Windows path test runs on Windows.** The test that builds `filepath.Join(base, "C:", "repos", "factory.git")` needs the same Windows skip as the test above or a real Windows temp path, otherwise `go test ./client` fails on Windows.

Run relevant tests/lint/vet including Windows vet and update the same branch/CR.
