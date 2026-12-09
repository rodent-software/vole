---
title: "Select CI jobs by platform and architecture"
state: merged
author: keenan
base: main
head: 67fe2b2a3b23d8594ac81ab3d015293867a9a8f7
head_ref: platform-and-architecture
created: 2026-12-08T22:25:15Z
merged_base: a459872956916aabfd66e868e0323b491f9083bc
merged_head: 67fe2b2a3b23d8594ac81ab3d015293867a9a8f7
merged_by: keenan
merged_at: 2026-12-09T16:41:05Z
---
# What this changes

A workflow job now declares the guest it runs in:

```yaml
platform: linux
architecture: amd64
runs-on: [gpu]        # optional machine or pool labels only
```

`platform` is `linux`, `macos`, or `windows`; `architecture` is `amd64` or
`arm64`. Both are required for a new workflow. Paca writes the macOS guest as
`darwin` in an image manifest; the workflow vocabulary is `macos`, and the
comparison maps the two.

The scheduler pins the pair on the run and only leases it to a runner that
advertises the same pair. `ci/execute.Capabilities` now reports the pairs the
executor can boot, and `vole runner` derives its set from that answer —
`linux/<host arch>` on Linux, `macos/arm64` plus `linux/arm64` on an arm64
macOS host. A Linux pair is only advertised once the guest assets are present.
`--guest` replaces the set for an operator who wants to restrict (or
deliberately expand) a machine.

`runs-on` is left for machine and pool labels such as `gpu`. A platform-shaped
label (`linux`, `macos`, `darwin`, `windows`, `amd64`, `arm64`, `aarch64`, and
the older spellings) is refused at push with a message that names `platform:`
and `architecture:` instead. The open question in the issue offered reject,
warn, or interpret temporarily; this takes reject, so the migration is explicit.

The paca executor checks the image's own guest against the job once the image is
available and refuses a mismatch before a VM starts. A local
`vole workflow run` refuses a job for another guest unless `--platform` and
`--architecture` name the pair deliberately; that override does not replace the
image check. The run record, the lease, the run page, and the Admin → Runners
page all carry the pair (the page shows what each connected runner advertises).

Vole's own workflow files, the packaged runner example, cloud-init, and the
workflow, runner, image, CLI and deployment docs are updated, along with
fixtures and tests. The mixed-fleet lease test queues a Linux/amd64 job and a
macOS/arm64 job together and proves each is taken only by a matching runner.

# Rollout note

This branch deliberately leaves `.vole/workflows` unchanged. The instance's
installed `vole` is the released build, whose pre-receive hook does not know the
new fields; pushing a workflow with `platform:`/`architecture:` is rejected
before this code can land. The migration of Vole's three workflows to the pair
is prepared locally on `platform-and-architecture-workflows` and must be pushed
after this lands and the instance and runners are upgraded. It is the commit
that closes #454.

# Verification

- `go test -race -count=1 ./...`
- `go vet ./...`
- `python3 scripts/check-deploy.py`, `python3 scripts/check-links.py`,
  `bash scripts/check-install.sh`
- `go run ./cmd/vole help --markdown` matches `docs/cli.md`
- `vole workflow check` on the migrated workflow files (on the follow-up branch)
