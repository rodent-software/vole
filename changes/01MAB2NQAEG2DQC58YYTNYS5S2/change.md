---
title: "Execute Windows guest jobs in the Paca executor and runner"
state: merged
author: keenan
base: main
head: 41de298b216c4f1a4c7f2b94c059534b4588f767
head_ref: windows-job-execution
closes:
  - 01MAB2GQDC48PHYHVYM0P6CK0Y
created: 2026-12-21T01:15:21Z
merged_base: 60e73f09e35ea38828521abaf9f5254839f87869
merged_head: 41de298b216c4f1a4c7f2b94c059534b4588f767
merged_by: keenan
merged_at: 2026-12-21T01:20:28Z
---
This is the execution slice stacked on the guest-contract and runner-advertisement change. It makes a prepared `windows/amd64` image runnable through the Paca executor and runner.

Changes:
- Added a shared guest path layout: POSIX `/workspace`, `/cache`, `/run/vole` and Windows `C:\workspace`, `C:\cache`, `C:\run\vole`.
- The Paca executor now maps `network: bridge` to `--network nat` for Windows, omits `--user`, defaults the work path per guest, validates Windows secrets targets, and produces Windows-safe share tags.
- Windows steps run through PowerShell (`powershell.exe -NoProfile -NonInteractive -Command`), secrets are rendered as PowerShell `$env:NAME = 'value'` assignments and dot-sourced, and Windows jobs no longer get POSIX `HOME`/`TMPDIR` settings.
- Agent/local workflow execution and credential paths use the guest layout; `GIT_SSH_COMMAND` uses forward-slash Windows drive paths for Git for Windows.
- Updated `docs/workflows.md`, `docs/runner.md`, `docs/deploy/windows.md`, and generated CLI help.

Verified with `go test ./ci/... ./cmd/vole`, `go run ./cmd/vole workflow check`, `gofmt`, and `git diff --check`. Full Windows execution still needs a live Windows Hyper-V runner smoke test; the stacked image-file slice follows.
