---
title: "Serve HTTPS from a Mac: privileged ports, ACME, and socket activation"
state: closed
author: keenan
created: 2026-11-21T20:06:45Z
labels:
  - deployment
assignees:
  - keenan
---
ACME needs port 80 (HTTP-01) or 443 (TLS-ALPN-01), and macOS refuses ports below 1024 to a non-root process. `vole serve` runs as an ordinary account by design, so `acme_email` / `acme_domains` cannot work on a Mac without one of:

1. **launchd socket activation** — a LaunchDaemon `Sockets` block owns 80/443 as root and hands the file descriptors to `vole serve`, which serves from them. The same mechanism is `LISTEN_FDS` on systemd, so it would improve Linux too.
2. **Run as root** — works, and gives up the property that the forge runs unprivileged.
3. **A terminator in front** — Caddy/nginx does TLS and Vole serves loopback. Contradicts "one binary", and is another thing to operate.

This issue is the decision; the work depends on it.

Scope (if 1):

- [ ] `serve` accepts inherited listeners: read `LAUNCHD_SOCKET`/`LISTEN_FDS` and `LISTEN_PID`, bind from fd 3/4, keep the existing `http_addr`/`https_addr` as the fallback.
- [ ] A LaunchDaemon plist with `Sockets` for 80 and 443, shipped by the tap, that passes them to a service running as the `vole` account.
- [ ] ACME and certificate storage unchanged; the ACME cache path and the challenge handler do not care which fd serves the request.
- [ ] Tests with a manually passed fd (no launchd needed): open a listener in the test, mark it inheritable, exec the binary, complete a request.
- [ ] Document the choice, including what it means for `brew services` (a LaunchAgent cannot own a privileged socket).

Acceptance criteria:

- On a Mac with the daemon installed, `https://<host>` serves with a Let's Encrypt certificate, and `vole serve` never runs as root.
- The same binary still binds its configured addresses when no fds are inherited.
- `docs/deploy/` explains all three options and why 1 is the recommended one.
