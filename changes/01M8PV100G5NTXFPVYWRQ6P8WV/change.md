---
title: "Serve HTTPS on macOS with socket activation"
state: closed
author: keenan
base: main
head: 54ccf66e63032dd8e5afd80f609d6e6be183e5f5
head_ref: macos-https-socket-activation
closes:
  - 01M7ZVFT2K43HVD7Z9PG8QAPPE
created: 2026-11-30T18:21:11Z
---
Implement the socket-activation path for HTTPS on macOS, the option picked in the decision on the issue.\n\n## What changed\n\n- `server/socketactivation.go`: `serve` now accepts inherited listeners. `activationEnv` reads `LISTEN_FDS`/`LISTEN_PID` (systemd) and launchd's `Listeners` contract, degrading to binding when no descriptors are present or the owner PID does not match. `httpListeners` prefers inherited fds over binding `http_addr`/`https_addr`, and `Run` uses it in place of its two `net.Listen` calls. ACME (cache, challenge handler, `ServeTLS`) is untouched.\n- `server/server.go`: the `Run` method calls `httpListeners` instead of binding directly.\n- `docs/deploy/macos.md`: a new 'Serve HTTPS with socket activation' section documenting the choice, the env contract, and the daemon plist, plus the explicit note that `brew services` (LaunchAgent) cannot own a privileged socket.\n\nThe tap repo carries the daemon plist at `share/launchd/software.rodent.vole.plist` (Sockets block for 80 and 443, running as `_vole`), committed separately.\n\n## Verification\n\n- Unit tests cover both env contracts, real-fd wrapping, bind fallback, and foreign-PID safety.\n- `TestServeAcceptsAnInheritedListener` execs the real `vole serve` with an inherited fd and completes a `/-/healthz` request over it — the acceptance criterion.\n- `mkdocs build --strict` and `scripts/check-links.py` pass; `go test ./server` passes.
