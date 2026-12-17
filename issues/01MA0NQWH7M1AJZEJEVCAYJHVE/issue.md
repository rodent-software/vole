---
title: "platform: windows is accepted by workflow validation but no runner can execute it"
state: closed
author: keenan
created: 2026-12-17T00:16:56Z
labels:
  - bug
  - ci
---
## Problem

`ci.ValidPlatform` accepts `windows` (`ci/guest.go`: "The set is the guests Paca can boot today"), so a workflow can declare:

```yaml
jobs:
  test:
    platform: windows
    architecture: amd64
```

It passes `vole workflow check` and is queued on push.

But no runner can advertise or execute a Windows guest:

- `ci/execute/paca.Executor.hostGuests()` advertises only `linux/<arch>` on Linux and Windows hosts and `macos/arm64` on Apple silicon. Even with #483, a Windows host advertises only `linux/amd64`.
- The Paca executor's job contract assumes POSIX guests: steps run through `/bin/sh -c`, guest paths are `/workspace`, `/cache`, `/run/vole`, and shares are Unix directory mounts. A Windows guest needs a different shell/path mapping and a share or copy mechanism.
- Paca itself can boot Windows guests (Hyper-V/HCS on Windows hosts, and Windows 11 arm64 raw disks through Virtualization.framework on Apple silicon, see `docs/windows.md`), so the gap is on Vole's executor side.

Result: a `platform: windows` job is accepted by validation, queues, and can never be leased. Forcing `--guest windows/amd64` only makes the job fail later in the executor instead of being refused up front.

## Suggested fix

Either refuse `platform: windows` at workflow validation with a clear message that Vole cannot run Windows guests yet (keeping `ci.ValidPlatform` and the documented platform list in sync with what executors advertise), or add Windows guest support to the Paca executor: boot a prepared Windows VHDX/raw-disk image, make workspace/cache available through VSMB or agent copy-in/out, and define how steps execute in cmd/PowerShell with `/workspace`, `/cache`, and `/run/vole` mapped to Windows paths.
