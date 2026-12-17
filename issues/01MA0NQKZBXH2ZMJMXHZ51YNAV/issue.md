---
title: "Windows CI runner is documented in runner.md but deploy/windows.md says it is unsupported, and nothing installs it unattended"
state: closed
author: keenan
created: 2026-12-17T00:16:47Z
labels:
  - bug
  - docs
---
## Problem

Windows CI runners for `linux/amd64` HCS Linux guests are supported in code, and the open change for them (#483, branch `fix/windows-local-guests`) updates `docs/runner.md` to document them:

> On Windows, install the Linux HCS assets with `paca assets install-linux`; they land under `%ProgramData%\Paca\assets\linux` as `vmlinuz` and `paca-initramfs.cpio.gz`. A Windows runner offers `linux/amd64` jobs, which run through HCS direct kernel boot.

Most of the rest of the documentation and packaging still contradicts this:

- `docs/deploy/windows.md` says "Windows is a server and client, not a runner", "Windows is not a Paca host yet", and "The Windows package does not include the CI runner. Run CI on a separate Linux machine; see Set up a runner on Linux."
- `docs/install.md` repeats that "the Windows package does not include the CI runner" and "Run CI runners on Linux".
- The MSI (`packaging/windows/vole.wxs`) installs the same `vole.exe`, which does include `vole runner` (`cmd/vole/runner.go` is not build-tagged), so saying the package does not include the runner is inaccurate.
- There is no Windows runner setup section beside `docs/deploy/linux.md#set-up-a-runner-on-linux` and the macOS launchd installer. `vole service install` only registers `serve --config`; it cannot install or supervise `vole runner`, and no installer or documented Scheduled Task path exists for the runner. On a Windows 11 26300 host I had to build `vole.exe` from source, put `paca.exe` on PATH, hand-write a `.cmd` wrapper (PATH and `PACA_BIN`), and register a logon-triggered Scheduled Task just to keep a runner connected; it stops when the interactive logon session ends, and register it as a machine service needs elevation.

## What should happen

- Settle that Windows runners are supported and make `docs/deploy/windows.md` and `docs/install.md` agree with `docs/runner.md`.
- Document Windows runner setup: `paca assets install-linux`, PATH/`PACA_BIN`, `PACA_HOME` (`%ProgramData%\Paca`), known_hosts, and how to keep it running.
- Provide a supported way to run the runner unattended on Windows (extend `vole service` or have the installer create a Scheduled Task/service), rather than depending on a logged-in user or a hand-written wrapper.
