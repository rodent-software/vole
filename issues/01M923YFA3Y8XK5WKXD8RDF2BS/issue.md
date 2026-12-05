---
title: "Implement a Paca executor backend for macOS jobs"
state: closed
author: keenan
created: 2026-12-05T03:28:44Z
labels:
  - ci
---
Paca replaces Tart as Vole's macOS execution backend.

Paca is a macOS-only OCI runtime with prepared macOS images, a vsock agent,
persistent `create`/`exec`, virtiofs shares and artifact copy-out. The Paca repo
now has the guest-path prerequisite (#34): prepared images expose `/workspace`,
`/cache` and `/run/vole`, and `--share` accepts an explicit guest mount point.

Implement it against the landed `ci/execute.Executor` seam (#422) rather than
Tart:

- `ci/execute/paca`: Probe, Prepare, Start, Exec, Stop, Reconcile, Prune.
- `vole runner --executor paca` (or the flag surface agreed in #423) selects it;
  container remains the default.
- First cut uses a local prepared Paca image named by `image:`; no image-file,
  network, services or resource limits. Capabilities report that honestly.
- `Start` creates a run with `/workspace`, `/cache` and `/run/vole` shares; each
  step is `paca exec --user admin --cwd /workspace --env ...`.
- Reconcile removes stale `vole-*` runs after a killed runner.
- Later: pull an OCI macOS image in Prepare, VM budget scheduling, keychain.

Acceptance: `vole workflow run`/a runner on this Mac completes a job whose steps
are `sw_vers` and `xcodebuild -version`, with logs, exit status, cache and
artifacts; the attempt record says `paca`.

Depends on Paca #34 (path/share support). This supersedes the Tart backend
decision in #356.
