---
title: "Reach Tart parity on Vole's macOS path"
state: closed
author: keenan
created: 2026-12-05T06:54:32Z
labels:
  - ci
---
The target is **Tart parity on Vole's macOS path**, not Docker parity. Paca is a
macOS VM runtime; Linux workflow jobs stay on Docker, Podman or Apple
`container`. A feature macOS cannot express is refused before the job starts; it
is not emulated with host containers or a Linux service image.

What parity means, from Paca's `docs/tart-parity.md`:

- a workflow that works on a Tart-backed Vole runner works on a Paca-backed one,
  except where macOS cannot express the feature;
- one job is one prepared macOS guest, cloned from a digest-pinned image, with
  the checkout, cache, event data and secrets in it;
- steps, environment, working directory, user, timeouts, cancellation, logs,
  exit status, artifacts and pages behave as they do in the container backends;
- a killed runner leaves nothing the next one cannot reclaim;
- the runner's own disk stays bounded.

This is Vole's side of Paca #25. It is not a request for a Docker CLI clone, a
Linux guest, service containers, or OCI runtime-spec parity.

Remaining macOS-path work:

- [ ] Enforce `network: none` by starting the VM without a network device, then
      advertise `Network` and implement `network: bridge` as the VM's NAT
      offering.
- [ ] Pull an `image:` registry reference in `Prepare`; define `image-file:` as
      a VM recipe that starts from a prepared image and snapshots a new one.
- [ ] Build, push and pull `tahoe-xcode` by digest instead of copying it by hand.
- [ ] Inject and remove a temporary keychain and signing identity for Xcode jobs.
- [ ] Make cancellation and cleanup work for a booting or wedged VM.
- [ ] Map memory and CPU from the job and advertise `Limits`.
- [ ] Implement `Executor.Prune` for VM disk and images.
- [ ] Make copy-in/copy-out the job-tree default; keep `--share` opt-in.

Features that are not part of this tracker: Linux jobs, Linux OCI service
containers, Docker/Podman flag parity, and extending Paca's runc compatibility
surface for Vole. Those belong to the container backends or are explicitly
non-goals in Paca #25.

Acceptance: a real macOS workflow runs the same way on a Tart-backed runner and
a Paca-backed runner, and a signed/notarized Xcode build runs on Paca. Parity is
measured on Vole's `ci/execute.Executor` contract, not on Tart's CLI.
