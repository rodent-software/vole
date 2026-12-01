---
author: keenan
created: 2026-12-01T17:55:47Z
reply_to: ""
---
Milestone 1 smoke test on real Windows, and one new finding

The guest is up: **Windows Server 2022 Standard Evaluation, Server Core**
(installation type `Server Core`, `10.0.20348`), running under Docker with KVM
(`dockur/windows`), 3 GB RAM / 4 vCPU / 40 GB disk. It is a local, throwaway
machine on the host's loopback SSH port; evaluation limit is 180 days.

What it proved about the merged build (`0.2.0-devel+215f8aebc38e`):

- `vole.exe version` and `vole.exe help` work from a cross-compiled
  `windows/amd64` binary; no unix-only code was reached on the way in.
- `vole serve` refuses at the guard this issue added, with the sentence it was
  written to say:
  `data directory C:\Users\keenan\forge\data: cannot remove world access from a
  secret directory on windows: the permission check has no equivalent there yet`.

New finding for milestone 2, found before the guard could run:

- `ssh_socket` defaults to `/run/vole/ssh.sock`, and configuration validation
  requires an absolute path. On Windows the default fails as
  `ssh_socket must be an absolute path, got "/run/vole/ssh.sock"`, so milestone 2
  needs a per-platform default (`%ProgramData%\vole\ssh.sock` or a named pipe)
  and a decision on whether a unix-domain socket is used for the front door at
  all. Filesystem paths elsewhere in the configuration will want the same audit.

Milestone 2 work, in the order the guest will exercise it:

1. `internal/secure`: ACL hardening. Remove inheritance and grant the current
   user (and `SYSTEM`/`Administrators` where the service runs as one) full
   control, nothing else, then verify the DACL on the next open. Until the
   verification exists, the refusal stays.
2. `internal/audit`: owner SID against the process token, replacing the uid
   check, and an ACL check replacing the 0600 check.
3. Paths and defaults: `ssh_socket`, the `/var/lib/vole`-shaped defaults, and any
   other POSIX absolute path in `forge/config`.
4. CI runner: Job Objects for `newProcessGroup`/`killProcessGroup`, and
   `Process.Signal(SIGTERM)` returning `EWINDOWS` for graceful stop.
5. `internal/sshdconfig` and `vole ssh-config --platform`: a Windows OpenSSH
   drop-in, if the front-door arrangement is wanted on Windows.
