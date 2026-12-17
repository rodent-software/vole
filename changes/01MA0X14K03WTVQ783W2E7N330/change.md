---
title: "Use guest slugs for workflow jobs"
state: merged
author: keenan
base: main
head: 1d1689f8c7d88322f89f456bbb1c5bf3e6b31e41
head_ref: guest-slugs
closes:
  - 01MA0VC10404NZWEK7Y5ZNK2TC
created: 2026-12-17T02:24:19Z
merged_base: e3d0b72ad9cf1deacb39c7c4aca7990a1022a1b6
merged_head: 1d1689f8c7d88322f89f456bbb1c5bf3e6b31e41
merged_by: keenan
merged_at: 2026-12-17T02:52:26Z
---
Implements #489 by replacing the separate `platform` and `architecture` workflow fields with one `guest: <os>-<arch>` slug, and drops the earlier matrix approach from this change request.

## What changed

- Workflows accept `guest: linux-amd64`, `guest: linux-arm64`, or `guest: macos-arm64`. The slug parses into the existing internal platform/architecture pair, so scheduling, runner leases, image matching, and run records are unchanged.
- `ParseGuestSlug` validates slugs and rejects unknown pairs, slash spellings, and unsupported Windows guests. `Guest.Slug()` provides the workflow spelling while the lease wire keeps `linux/amd64`.
- The legacy `platform:`/`architecture:` pair remains accepted for compatibility while existing workflow files migrate; mixing it with `guest:` on one job is rejected.
- Local `vole workflow run` replaces `--platform`/`--architecture` with `--guest <os>-<arch>`; `docs/cli.md` is regenerated.
- Jobs stay independent; documentation replaces the platform/architecture reference with `guest` and explains sharing steps across guests with YAML anchors/merge keys. No matrix expansion, no base-job run field, and no schema migration.
- `.vole/workflows` keep the legacy pair in this CR because pre-receive on the running instance still uses the previous validator; moving them to `guest:` should follow deployment of this change.

## Verification

- `gofmt -l .` (clean), `CGO_ENABLED=0 go vet ./...`, `CGO_ENABLED=0 go build ./...`, `go run ./cmd/vole workflow check`
- `CGO_ENABLED=0 go test ./ci ./cmd/vole ./forge/landing -count=1`
- Targeted `./server` tests for workflow validation/queueing/guest matching
- `CGO_ENABLED=1 go test -race` on the changed parser, CLI, and server paths
- `python3 scripts/check-links.py`
