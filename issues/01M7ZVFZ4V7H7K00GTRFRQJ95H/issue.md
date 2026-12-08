---
title: "Run CI on a Mac: the runner in a container VM, and native macOS jobs"
state: closed
author: keenan
created: 2026-11-21T20:06:50Z
labels:
  - deployment
assignees:
  - keenan
---
A Mac can run `vole runner` today, because the job still executes in a Linux
container — inside a podman machine or Docker Desktop VM. Nothing in `ci/agent` or
`ci/container` assumes Linux on the host, but nothing checks the macOS-specific
failure modes either. A Mac can also run a job that needs macOS itself, and that
half is now done.

This issue keeps the first half open.

## The runner on a Mac, with a container VM

- [ ] Verify and bound the shared-path assumption: bind mounts only work under paths the VM shares (`$HOME`, `/Users`, `/private`, `/var/folders` for podman machine; `/Users`, `/Volumes`, `/private`, `/tmp`, `/var/folders` for Docker Desktop). Check `--dir` and the job tree at startup and fail with a sentence, not a runtime error from the middle of a job.
- [ ] `Probe` should say "start it with `podman machine start`" when `<runtime> info` fails on darwin.
- [ ] Confirm `--userns keep-id`, `--tmpfs`, `--pids-limit`, and `--security-opt no-new-privileges` behave the same through the VM, and that the bind-mounted job tree is writable by the job's `--container-user`.
- [ ] Say in the docs that job I/O goes through virtiofs and is much slower than a Linux runner, and that `--dir` on an external volume is not shared.
- [ ] `vole runner` under a LaunchAgent, so it starts with the session and survives a logout.

## Native macOS jobs — answered, and implemented

The decision recorded here on 2026-11-26 stands: **jobs never run on the runner
host.** A macOS job means the steps run inside a macOS guest, launched by the
runner the same way it launches a container.

What changed is the substrate. The Tart spike in the comments below is superseded:
Tart moved to `openai/tart` under FSL-1.1-ALv2, whose Permitted Purpose excludes a
product that offers substantially similar functionality, and Vole ships a macOS
runner. The backend is Paca instead:

- `ci/execute/paca` and `vole runner --executor paca` landed in #429;
- a prepared macOS guest runs the smoke workflow and a real unsigned `xcodebuild`
  build (`docs/runner.md`, [Paca #37](https://rodent.software/paca/n/37));
- the image format is still Tart's OCI layout, so `ghcr.io/cirruslabs/macos-*`
  images assemble without conversion;
- the remaining gaps are parity, not architecture: #434 for Vole, [Paca #25](https://rodent.software/paca/n/25) and
  Paca's `docs/tart-parity.md` for the backend.

So there is no "native host job" and there will not be one. The trust boundary is
unchanged, the "not sandboxed" caveat does not apply, and the macOS path is a
guest with a `runs-on: macos` label.

## Acceptance criteria

- A Mac runner completes a job from a real repository, and a `--dir` outside the
  shared set fails at startup with an explanation.
- The docs say what a Mac runner can and cannot run.
- [x] The native-job question has an answer recorded here, and the answer is
  implemented (Paca).
