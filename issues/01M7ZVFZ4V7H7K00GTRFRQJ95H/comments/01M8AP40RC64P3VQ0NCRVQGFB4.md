---
author: keenan
created: 2026-11-26T01:04:34Z
reply_to: ""
---
Tart spike results (on an Apple M1 Pro, macOS, Hypervisor.framework available):

- Tart installs from the `openai/tools` tap (`brew install openai/tools/tart`); it
  was transferred there from Cirrus Labs and is no longer at `cirruslabs/cli`.
  On Homebrew 7.x the tap must be trusted first (`brew trust --cask openai/tools/tart`).
- `tart --version` → 2.42.0. It runs natively with no kernel extensions:
  `sysctl kern.hv_support` is 1, so it uses Hypervisor.framework.
- `tart create <name> --from-ipsw <path|"latest">` builds a full macOS VM, and
  `tart create <name> --linux` builds a Linux VM. `tart run --no-graphics` runs
  headless; `tart ip` reports the guest address for SSH.
- `--disk` accepts a remote OCI image (e.g. `ghcr.io/cirruslabs/xcode:16.0:ro`),
  so a registry-hosted macOS toolchain image is the natural unit for a "native
  macOS" CI job: same pattern as the container images Vole already pulls.

Conclusion: Tart is the right substrate for the "native macOS jobs" half of this
issue, not a Linux container VM. A Tart macOS VM is what can run Xcode builds,
codesigning, and `.pkg` assembly. The open question is the trust boundary (the
issue's second half): running repository code directly on the Mac, explicit
`runs-on` label, no secrets by default, documented "not sandboxed".
