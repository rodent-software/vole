---
title: "Execute Windows guest jobs in the Paca executor and runner"
state: closed
author: keenan
created: 2026-12-21T01:12:37Z
labels:
  - ci
assignees:
  - keenan
---
Once windows-amd64 is accepted and advertised, the Paca executor and agent still assume POSIX guest paths, /bin/sh, --user selection, and Linux share tags.

Work:
- Add a guest layout for workspace, cache, run directory, event, secrets, and credential paths: POSIX /workspace, /cache, /run/vole and Windows C:\workspace, C:\cache, C:\run\vole.
- In the Paca executor, map bridge networking to nat for Windows, omit --user for Windows, default the work path per guest, validate the Windows secrets target path, and produce Windows-safe share tags.
- Run Windows steps with PowerShell, render the secrets file as PowerShell assignments and dot-source it, and avoid POSIX-only HOME/TMPDIR and ulimit settings on Windows.
- Make credential paths and GIT_SSH_COMMAND work on Windows, and update agent/local workflow execution and tests.
- Update runner and workflow docs, including deploy/windows.md, to describe Windows jobs and remove the unsupported note.

Acceptance:
- A prepared windows/amd64 image runs a job end to end on a Windows runner through paca create/exec/cp, with live shares, secrets, events, and credentials at Windows paths.
- The executor never passes --user to a Windows guest, uses --network nat for bridge requests, and uses PowerShell for steps.
- Tests cover Windows path layout, share tags, secrets rendering/sourcing, network and user flags, and credential paths.
