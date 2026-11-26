---
author: keenan
created: 2026-11-26T18:12:40Z
reply_to: ""
---
Spike: how to run macOS jobs without running anything on the host.

Confirmed the decision: jobs never run on the runner host. The question is which
execution surface the runner drives, and I explored both Tart and the underlying
Virtualization.framework.

## Findings

### 1. Tart is nearly a drop-in for the container model

Tart 2.42 (from the `openai/tools` cask — Cirrus transferred it) now exposes a
container-shaped surface, not just "run a VM and SSH in":

- `tart pull ghcr.io/cirruslabs/macos-sonoma-xcode:latest` — OCI registry pull,
  the same registry model the runner already uses for container images. The
  Cirrus macOS images carry the Tart Guest Agent.
- `tart create --from-ipsw <path|"latest">` — build a VM from a recovery IPSW.
- `tart run --no-graphics` — headless, like `docker run -d`.
- `tart exec <name> <command>` — run one command in the running VM, with `-i`/`-t`.
  This is the critical primitive: it maps to `docker exec`, and it exists because
  the Cirrus images ship the Tart Guest Agent. (A vanilla IPSW VM has no agent, so
  it would need one installed — a bootstrap step.)
- `--dir <[name:]path[:options]>` — virtiofs directory sharing (macOS 13+ both
  sides), which is the analogue of the runner's bind mount. Guest mounts it under
  `/Volumes/My Shared Files`.
- `tart ip`, `tart set --cpu/--memory`, `tart stop`, `tart delete`.

Gaps versus the OCI model the runner assumes today (`ci/container`):
- No `--pids-limit`, no `--userns`, no `--security-opt no-new-privileges`, no
  `--tmpfs`. A VM is a whole machine; those cgroup/DAC switches do not exist.
  `--dir` (virtiofs) is the only sharing primitive, and there is no `:ro` tmpfs
  equivalent.
- `tart exec` output/exit-code semantics need verification against a real booted
  image (I could not pull one here — the Cirrus macOS images are ~63 GB and that
  download is not feasible in a spike session).

### 2. Alternative: embed Virtualization.framework directly

Apple's Virtualization.framework is what Tart builds on, and it has a mature Go
binding: `github.com/Code-Hex/vz/v2` (v2.x). This would let `vole runner` launch a
macOS VM as an in-process library call on darwin instead of shelling out to a
`tart` binary.

Trade-offs:
- Pro: no external `tart` dependency; one binary stays true (the binding is
  cgo'd, darwin-only, so it compiles only into the darwin build).
- Con: we re-implement Tart's registration, guest-agent protocol, virtiofs mount,
  and image-cache logic. Tart has already solved those; a direct framework
  integration is a much larger surface to own and keep aligned with Apple's API.

## Options to support a "macOS job"

**A. A `tart` runtime, peer of `docker`/`podman`/`nerdctl`.** Add `tart` to the
   runtime allowlist and teach `ci/container` a second execution backend that
   maps `Start`→`tart run --no-graphics`, `Exec`→`tart exec`, `Stop`→`tart stop`,
   `Probe`→`tart list`/`tart --version`. This reuses the job model, the spool, the
   lease, and the SSH reporting unchanged. Isolation flags with no VM analogue are
   documented as no-ops or refused for VM jobs. Lowest risk, smallest change, keeps
   the binary only shelling out.

**B. Embed `vz` (Virtualization.framework) in-process.** The most "one binary"
   outcome, and the most work: own image handling, the guest-agent protocol, and
   virtiofs ourselves on top of `vz`. Justified only if shipping a `tart` binary
   is unacceptable and we want to drop the external dependency.

**C. A distinct "VM job" schema concept** (e.g. an `image:` that resolves to a VM
   and a runtime field that names `tart`). More explicit than A but adds workflow
   schema we have to teach and validate, with little benefit over A, since A
   already fits the `--container-runtime` knob.

## Recommendation

Go with **A**: treat Tart as another container runtime. The CLI shape is close
enough that the job model and everything around it (lease, spool, log stream,
credential boundary) is untouched; only `ci/container` gains a Tart backend. This
also matches the existing `--container-runtime` flag, so `vole runner
--container-runtime tart --label mac` already reads as the answer.

Open questions before the implementation (not blockers for the runner-on-Mac
checks already listed in the issue):
1. Verify `tart exec` faithfully passes stdout/stderr and the exit status (needs a
   small bootable guest with the agent — a Linux cloud image works and avoids the
   63 GB macOS download).
2. The guest-agent bootstrap story for a non-Cirrus image (vanilla IPSW has no
   agent); for the first cut, require a Cirrus/agent-carrying image and document
   it.
3. Decide the isolation story: which `--container-*` flags are refused vs. ignored
   for a VM job, and say so in the run record.
