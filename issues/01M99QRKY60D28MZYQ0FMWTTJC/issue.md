---
title: "Select jobs by platform and architecture, not runs-on labels"
state: closed
author: keenan
created: 2026-12-08T02:29:45Z
labels:
  - ci
---
`runs-on` currently doubles as both platform selection and arbitrary runner-label matching. That is the wrong model now that Vole dispatches Paca guests: a job's guest OS and architecture are contract fields, not labels a workflow author has to remember to spell.

## Decision

Add two dedicated job fields:

```yaml
jobs:
  test:
    platform: linux          # linux, macos, windows, ...
    architecture: arm64      # amd64, arm64, ...
    runs-on: [gpu]           # optional non-platform labels only
```

- `platform` selects the guest operating system.
- `architecture` selects the guest CPU architecture.
- `runs-on` remains for non-platform machine and pool labels such as `gpu`, `metal`, or a named runner pool. It is no longer how a job says "linux" or "macos".
- A runner advertises the platforms and architectures it can actually execute. The scheduler leases a job only to a runner that advertises the requested pair, in addition to any `runs-on` labels.
- A runner starts from its host platform and architecture. A Paca runner may advertise more than one pair: a macOS arm64 host can run macOS arm64 and Linux arm64 guests, for example. The advertised set must come from what the executor can actually boot, not from the host alone.
- A platform/architecture mismatch is refused before an image is prepared or a VM is started.

## Work

- [ ] Define the workflow schema for `platform` and `architecture`: values, required or defaulted, and whether `image:`/`from:` may imply them.
- [ ] Add both fields to workflow parsing, validation, pinning, run records, the API, and the run page.
- [ ] Add the platform/architecture pair (or set) to `ci/execute.Capabilities` and to the runner lease request. The server matches it before a job is leased.
- [ ] Derive the default runner capabilities from its host and from the executor. Paca should report which guest platforms/architectures it can boot; allow an operator override for a deliberately restricted or expanded runner.
- [ ] Make `vole workflow run` check the local host against the job. A job for another platform/architecture should be refused or skipped with a clear message, not run in the wrong guest. Decide whether `--platform`/`--architecture` overrides are allowed for local runs.
- [ ] Validate the image against the requested pair. With Paca-native base images (#453), `macos-tahoe` cannot be selected for `platform: linux`/`architecture: amd64`; reject it at push or queue time.
- [ ] Migrate Vole's own workflows from `runs-on: [linux]`/`[macos]` to `platform:`; keep `runs-on` only for real labels.
- [ ] Update workflow docs, runner docs, CLI reference, migration notes, and tests. Add a mixed-fleet test where a Linux/amd64 job and a macOS/arm64 job are queued together and each is leased only by a matching runner.
- [ ] Decide what to do with platform-shaped `runs-on` labels in existing workflows: reject them with a migration message, warn, or interpret them temporarily.

## Open questions

- Is `platform` the **guest** platform or the **runner host** platform? The proposal is guest, because that is what the workflow and image contract describe.
- Must every job declare `platform` and `architecture`, or may they be inferred from a Paca image digest? A missing pair is currently ambiguous and should not silently mean "any".
- Can one runner offer a set of pairs, and how does it describe that? `linux/amd64`, `macos/arm64`, and later `windows/amd64` are the obvious first entries.
- Naming: `architecture` vs `arch`; `platform` vs `os`; `macos` vs `darwin`; `arm64` vs `aarch64`.
- How do `platform`, `architecture`, `runs-on`, `image`, and `image-file` compose? Which combinations are invalid?
- What is the Windows story under #423/#70, and does a Windows guest runner advertise `windows` or a more specific image capability?
- How do we keep queued jobs from waiting forever when no runner advertises the requested pair? A clear "no runner offers macos/amd64" diagnostic is part of the answer.
- Does `runs-on` survive at all, or is it reduced to a small non-platform label set with platform-shaped labels rejected?

## Acceptance

- A job declares `platform` and `architecture`; `runs-on` no longer has to carry either.
- The scheduler never leases a job to a runner that does not advertise the requested pair.
- The runner's advertised pairs reflect what its executor can boot.
- Local runs refuse a job for another platform/architecture unless explicitly overridden.
- A mismatch between the image and the requested pair fails before preparation.
- Vole's own workflows use `platform`/`architecture`; docs and tests cover a mixed Linux/amd64 and macOS/arm64 fleet.

Related: #453 (Paca-native base images), #423 (VM backends), #434 (macOS parity), #356 (Mac runner), and CR #452, whose current `runs-on: [linux]`/`[macos]` labels are the interim model this issue replaces.
