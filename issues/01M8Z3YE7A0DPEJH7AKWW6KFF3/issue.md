---
title: "P2: Track virtual-machine execution backends"
state: open
author: keenan
created: 2026-12-03T23:31:00Z
labels:
  - ci
  - deployment
  - p2
assignees:
  - keenan
---
The runner can now be built for a VM as well as a container: #421 landed
`ci/execute.Executor` (#422), so `ci/agent` and `vole workflow run` ask a backend
for an environment instead of starting a container, and a backend states what it
can honour through `Capabilities`. Everything around a job — the lease, the saved
checkout, the cache, the log stream, the artifact publish, the record — is
unchanged by which backend runs it.

This is the tracker for the backends themselves. It exists so the decision about
*which* virtual machines Vole supports is made once, before three packages are
written against three hypervisors, rather than one package at a time.

The rule from #356 still holds and is not up for renegotiation here: **repository
code never runs on the runner host.** A VM job means the steps run in a guest, not
on the machine. The VM is the isolation boundary, exactly as the container is
today.

## What a backend would be for

Two different reasons, which is why the ordering below is not by difficulty:

1. **A job that needs an OS no container can provide.** Xcode, codesign and a
   `.pkg` need macOS. MSVC and a Windows installer need Windows. There is no OCI
   image of either, so the guest *is* the job environment.
2. **A stronger boundary for a Linux job.** A per-job kernel instead of a shared
   one, no dependency on a container runtime on the host, and no `docker` group
   that is effectively root. The job still runs its OCI image inside the guest, so
   no workflow changes.

Reason 1 is what #356 is about. Reason 2 is the microVM part of this issue, and it
is the half that does not need a new image or workflow concept at all.

## The host/guest matrix

This is the part that decides everything else: there is no single hypervisor that
covers the matrix, so "support VMs" is really "pick a hypervisor per host/guest
pair".

| Host | Linux guest | macOS guest | Windows guest |
|---|---|---|---|
| Linux, with `/dev/kvm` | firecracker, cloud-hypervisor, qemu/KVM | — | qemu/KVM, or a cloud instance |
| Apple silicon | vz (Tart), qemu/HVF | **vz only** (Tart), Apple hardware, SLA-capped | vz cannot: it runs Arm guests, and a Windows Arm guest is not MSVC CI |
| Intel Mac | vz, qemu/HVF | vz cannot run a macOS guest on Intel | qemu/HVF, slow |
| Windows | WSL2/Hyper-V (which is the container path) | — | Hyper-V |

Consequences worth stating on the record:

- **firecracker is not an option on a Mac or a Windows host.** It needs KVM. A
  macOS host runs Linux guests through vz or qemu, which is a different code path
  from a Linux host's.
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

### 1. macOS guest, via Tart — #356

First because it is the reason the interface exists and because the spike already
verified the primitives: `tart pull` from an OCI registry (so image pinning by
digest carries over), `tart run --no-graphics`, `tart exec` with faithful
stdout/stderr/exit status, and `--dir` as the virtiofs share. #356 holds the spike
notes and the decision that jobs never run on the host.

Open questions for it, which this tracker inherits:

- `Capabilities`: `Services` almost certainly false (a service would need a second
  guest and a network with DNS aliases), `Network` probably false for the first
  cut, `Limits` true at boot (`--cpu`/`--memory`), `Root` true as provisioned.
- Boot cost is tens of seconds, so `Start` has to beat while it boots, or the
  backend keeps a warm guest. `Runner.Beat` is the hook for the first; decide
  between it and snapshot/warm-pool before writing the code.
- The `/cache` share is virtiofs, which is much slower than a bind mount. That is
  a documented cost of a Mac runner, not a bug to hide.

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
- **What selects a backend?** `--container-runtime` names a CLI whose sibling
  flags (`--container-user`, `--container-pids`, `--container-tmpfs`,
  `--container-userns`) mean nothing for a guest. #356 recommended
  `--container-runtime tart`; the landed interface makes that read badly now that
  the backend is not a container runtime. Decide `--executor <name>` (or similar)
  and keep the `--container-*` flags where they belong.
- **Where do VM images come from?** A container image is a registry reference
  pinned by digest and nothing else is needed. A guest needs a disk image Vole
  distributes or provisions, with a pinning rule, an update path, and a size
  budget. For macOS, Tart's OCI-hosted images keep the existing model. For
  everything else, say who provides the base image.
- **What does the isolation claim become?** `docs/runner.md` describes the
  container's boundary ("no host mounts other than…", "no Docker socket…"). With a
  guest, the boundary is the VM and the shares are the only channel, so the same
  guarantees have to be restated per backend rather than assumed.
- **Heterogeneous fleets are permanent.** Three host platforms and up to three
  hypervisors means three CI matrices and three failure modes, in a project whose
  stated goal is staying understandable. Every backend added here should be able to
  name the site that needs it.

## Non-goals

- Running steps on the runner host. Decided in #356, unchanged.
- A second workflow schema. `image:`/`image-file:` either keeps working or the
  backend is not ready; a VM job is still a job with an image.
- Containers inside a macOS or Windows guest. The guest is the environment there.
- A hosted runner service. Each backend is something a site runs on hardware it
  owns.

## Done when

- A runner of each implemented kind completes a job from a real repository, and the
  attempt record says which backend and which guest OS ran it.
- `docs/runner.md` states, for each backend, what it can and cannot honour, and
  what the isolation boundary is.
- No backend silently runs a job with less than it asked for: a capability it does
  not have is a refusal, not a downgrade.
- `vole workflow check` and `vole workflow run verify` pass with the interface
  unchanged. A backend that needs the interface changed is a signal the seam was
  wrong, not that the backend is special.

## Subtasks

- [ ] #356 — macOS guest backend (Tart); the first implementation of the seam.
- [ ] Decide the flag surface that selects a backend (`--executor` vs. the
      `--container-runtime` allowlist).
- [ ] Decide whether the job's OS becomes a scheduling capability, and record the
      guest OS in the attempt record rather than the host's.
- [ ] Scope the Linux microVM backend as its own issue: hypervisor choice, kernel
      and rootfs supply chain, share transport, `Exec` transport.
- [ ] Scope the Windows guest backend as its own issue: step runner, base image and
      licensing, and the qemu-or-Hyper-V answer for Windows hosts.
- [ ] Document VM image distribution, pinning, and the hardware a macOS runner
      requires, before anyone buys the machine.
