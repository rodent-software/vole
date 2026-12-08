---
title: "P2: Track virtual-machine execution backends"
state: closed
author: keenan
created: 2026-12-03T23:31:00Z
labels:
  - ci
  - deployment
  - p2
assignees:
  - keenan
---
The runner can run a job in a container or in a macOS guest: #421 landed
`ci/execute.Executor` (#422), so `ci/agent` and `vole workflow run` ask a backend
for an environment instead of starting a container, and a backend states what it
can honour through `Capabilities`. Everything around a job — the lease, the saved
checkout, the cache, the log stream, the artifact publish, the record — is
unchanged by which backend runs it.

Paca is the first non-container backend: `ci/execute/paca` and
`vole runner --executor paca` landed in #429, and it runs a real unsigned Xcode
build ([Paca #37](https://rodent.software/paca/n/37)). This is the tracker for the rest — a Linux microVM and a
Windows guest — and for the decisions that belong to every backend.

The rule from #356 still holds and is not up for renegotiation here: **repository
code never runs on the runner host.** A VM job means the steps run in a guest, not
on the machine. The VM is the isolation boundary, exactly as the container is
today.

## What a backend is for

Two different reasons, which is why the ordering below is not by difficulty:

1. **A job that needs an OS no container can provide.** Xcode, codesign and a
   `.pkg` need macOS. MSVC and a Windows installer need Windows. There is no OCI
   image of either, so the guest *is* the job environment. The macOS half of this
   is done.
2. **A stronger boundary for a Linux job.** A per-job kernel instead of a shared
   one, no dependency on a container runtime on the host, and no `docker` group
   that is effectively root. The job still runs its OCI image inside the guest, so
   no workflow changes.

Reason 2 is the microVM part of this issue, and it is the half that does not need
a new image or workflow concept at all.

## The host/guest matrix

This is the part that decides everything else: there is no single hypervisor that
covers the matrix, so "support VMs" is really "pick a hypervisor per host/guest
pair".

| Host | Linux guest | macOS guest | Windows guest |
|---|---|---|---|
| Linux, with `/dev/kvm` | firecracker, cloud-hypervisor, qemu/KVM | — | qemu/KVM, or a cloud instance |
| Apple silicon | vz, qemu/HVF | **vz only**, Apple hardware, SLA-capped — Paca | vz cannot: it runs Arm guests, and a Windows Arm guest is not MSVC CI |
| Intel Mac | vz, qemu/HVF | vz cannot run a macOS guest on Intel | qemu/HVF, slow |
| Windows | WSL2/Hyper-V (which is the container path) | — | Hyper-V |

Consequences worth stating on the record:

- **firecracker is not an option on a Mac or a Windows host.** It needs KVM. A
  macOS host runs Linux guests through vz or qemu, which is a different code path
  from a Linux host's.
- **Tart is not an option for the macOS guest.** Tart moved to `openai/tart`
  under FSL-1.1-ALv2, whose Permitted Purpose excludes making it available in a
  commercial product or service offering substantially similar functionality — a
  forge shipping a macOS runner is that product. Vole cannot depend on it, so the
  macOS backend is Paca. The image format is not the locked part: Paca reads and
  writes Tart's OCI media types, so `ghcr.io/cirruslabs/macos-*` images assemble
  without a conversion step. Parity is [Paca #25](https://rodent.software/paca/n/25) and `docs/tart-parity.md` there;
  the Vole side of the remaining gaps is #434.
- **A macOS guest is only possible on Apple silicon.** Not on Intel Macs, not on a
  Linux host, not on AWS. Apple's SLA confines it to Apple hardware, in practice to
  two guests per host. The macOS backend is therefore a statement about the
  hardware a site owns, and the docs have to say so before anyone buys a machine.
- **A Windows guest is the only one with per-guest licensing.** macOS guests are
  covered by the hardware; a Windows guest needs the operator to hold the
  licensing. That belongs in the deployment docs, not in the code.
- **Nested virtualization** decides whether any of this works on a cloud instance:
  a runner that is itself a VM needs KVM exposed, which most instance types do not
  do.

## Order

### 1. macOS guest — done, with Paca

Implemented in `ci/execute/paca`; `docs/runner.md` documents the runner side. The
original plan here assumed Tart, and what replaced it should be recorded plainly:

- `tart pull` by digest became Paca's own OCI pull, in the Tart media types, so
  image pinning carried over.
- `tart run --no-graphics` became a prepared guest booting headless with the agent
  on vsock, with no SSH or DHCP once an image is prepared.
- `tart exec` became `paca exec`, with environment, cwd, user, streaming output,
  signals, timeout and exit status.
- `--dir` became `--share` (virtiofs). The benchmark says a live share is the
  wrong default for a small-file working tree: copy-in is the target, tracked in
  [Paca #25](https://rodent.software/paca/n/25).
- `--cpu`/`--memory` are accepted at create. Advertising them to the lease as
  `Limits` is still open (#434).

What is left on this path is parity, not new architecture: #434 is the list and
[Paca #25](https://rodent.software/paca/n/25) is the work.

### 2. Linux microVM

The isolation upgrade, and the one that needs no workflow change: the guest boots a
rootfs unpacked from the job's OCI image (or runs the image inside the guest), so
`image:`/`image-file:`, `/workspace`, `/cache`, `/run/vole`, the POSIX step shell,
and the secrets file all keep working. `Capabilities` would be the same as the
container backend except that it does not need a runtime on the host.

What it buys, concretely: a per-job kernel, removal of the rootless-Podman caveats
in `docs/runner.md` (the drop-ins, the setuid userns helpers,
`NoNewPrivileges=false`, "docker group is host root"), and a defensible answer for
untrusted contributor CI, which is the weakest part of the current trust story.

Costs to price before starting: a kernel and rootfs supply chain Vole would then
own (build, sign, update, CVE response) instead of delegating to registries; image
extraction; vsock or serial for `Exec`; virtiofs/9p for the shares; block-device
sizing; boot and shutdown inside the lease; and a hypervisor probe instead of
`<runtime> info`.

### 3. Windows guest

Last, and not because it is technically hardest to name but because it is hardest
to make *useful*: the step contract is a POSIX shell, so a Windows backend needs a
different step runner (`cmd`/`pwsh`, different quoting, no `export` file for
secrets), and its users want MSVC and a signed installer, which is a toolchain and
signing story as much as a runner story. It also has the licensing question above.

Answering "qemu everywhere, one backend" once, here, is worth doing even if
Windows is deferred: qemu is the only hypervisor that reaches an Intel Mac or a
Windows host at all, and if that is the answer for those hosts it should be the
answer for all of them, not a fourth special case later.

## Decisions this issue owns, not a backend

These are cross-cutting and would be made wrongly once per backend if left to
each:

- **Is the job's OS a capability or a label?** `runs-on` is opaque strings today,
  so `runs-on: macos` already matches any runner that carries the label, and a
  macOS runner could be handed a Linux job by accident. `Network` is already a
  capability negotiated in `runs.LeaseRequest`; the guest OS is a stronger case for
  the same treatment. Related: the attempt record's `OS` is the *host* OS
  (`runtime.GOOS`), which is misleading for a Linux host running a macOS guest.
- **What selects a backend?** Decided and landed: `--executor <name>`, with the
  `--container-*` flags staying with the container backend. A second backend must
  not add its own sibling flags to `--container-runtime`.
- **Where do VM images come from?** For macOS, Paca's OCI images in the Tart media
  types, so the registry-and-digest model carries over unchanged. For a microVM or
  a Windows guest, still open: say who provides the base image, how it is pinned
  and updated, and what its size budget is.
