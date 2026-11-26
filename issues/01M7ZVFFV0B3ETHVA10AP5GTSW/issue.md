---
title: "Test Vole on macOS before a release"
state: closed
author: keenan
created: 2026-11-21T20:06:34Z
labels:
  - deployment
assignees:
  - keenan
---
Every CI job runs in a Linux container, including a job on a `--label darwin` runner, so nothing in CI can execute the test suite on macOS. `GOOS=darwin go vet ./...` proves the tests compile; nothing runs them. A release could ship a Mac binary whose server paths, socket handling, or runner assumptions are wrong, and only a user would find out.

Scope:

- [ ] `scripts/check-macos.sh`: `go test ./...` plus an end-to-end pass of the features a Mac user touches — init, account, repo, clone over the built-in SSH listener, issue, change request, release attach, LFS, a site, and `vole admin db check` and `db backup`.
- [ ] A documented pre-release step that runs it, and a line in `RELEASING.md` saying a macOS artifact is only signed off when it has run.
- [ ] Audit what APFS does differently: case-insensitive paths (two files differing only in case), `core/lfs/lfs.go`'s `os.Link` assumption (same volume), and `/private` symlink handling in paths that are compared.
- [ ] Decide whether CI should enforce it: that needs a job mode that executes steps on the runner host instead of in a container, which is the trust-model change tracked on the macOS runner issue.

Acceptance criteria:

- A maintainer on a Mac runs one command and gets a pass or a specific failure per feature.
- The audit either fixes or documents each APFS difference that can bite a repository or a site.
- `RELEASING.md` says which check a macOS artifact needs before it is published.
