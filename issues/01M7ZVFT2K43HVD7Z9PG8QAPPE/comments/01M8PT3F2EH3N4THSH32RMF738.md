---
author: keenan
created: 2026-11-30T18:05:03Z
reply_to: ""
---
Decision: serve HTTPS on a Mac with launchd socket activation (option 1).

Three ways were on the table for getting ACME's port 80/443 below the
unprivileged floor on macOS:

1. launchd socket activation — a LaunchDaemon owns 80/443 as root and passes the
   file descriptors to `vole serve`, which never runs as root.
2. Run as root — works today, but gives up the property that the forge runs
   unprivileged, and it is the one thing the rest of the design deliberately
   avoids.
3. A terminator in front (Caddy/nginx) — contradicts "one binary to operate" and
   adds a second thing to configure, renew, and trust.

Pick 1. It keeps the forge unprivileged, stays one binary, and reuses the same
mechanism Linux already has (`LISTEN_FDS`): launchd's `Sockets` block is the macOS
analogue, so the code path serves both operating systems.

## What it means concretely

- `serve` reads `LISTEN_FDS`/`LISTEN_PID` (launchd passes `Listeners`; systemd
  passes the same contract) and `LAUNCHD_SOCKET`/`LISTEN_PID`. When present it
  serves HTTP from one inherited fd and TLS from the other instead of calling
  `net.Listen` on `http_addr`/`https_addr`. When absent, it binds exactly as it
  does today, so nothing changes for a hand-run or containerized instance.
- The ACME cache, the challenge handler, and the TLS config are untouched: the
  issue's reading is confirmed by the code — `acmeSetup.httpHandler()` (HTTP-01 +
  redirect) and `ServeTLS` do not care which fd is underneath.
- The tap ships a LaunchDaemon plist with a `Sockets` block for 80 and 443,
  running as the `_vole` account. A LaunchAgent cannot own a privileged socket,
  so `brew services` keeps serving the unprivileged loopback addresses; the
  daemon is the HTTPS path.

## The only thing to validate before coding

launchd's `Sockets` block hands fds one at a time through `launchd`'s `Listeners`
environment dict, not a flat `LISTEN_FDS` count like systemd. The plan is to
normalize both into the same two-fd contract in `serve`, and to test it with a
manually inheritable fd in the test suite (no launchd needed), the way the issue
sketches. That, plus a single `stdin`-based smoke run under a real
`launchctl submit`/plist on a Mac, is the proof the plist and the fd handoff
agree.

## Explicitly out of scope

- Native root-on-443 with `CAP_NET_BIND_SERVICE`-style flags (the Linux package
  already documents this for systemd; on macOS there is no capability mechanism,
  so root or socket activation are the only two choices.)
- A terminator proxy in front.
