---
title: "Convert this repository's definitions to Pacafiles"
state: merged
author: keenan
base: main
head: 4441281c18e6b94dcfe83ff13c900b4f6fd74f56
head_ref: pacafile-definitions
created: 2026-12-09T21:02:59Z
merged_base: 0d6750455392528ddaf0a75068bf6e20eba8cc0e
merged_head: 4441281c18e6b94dcfe83ff13c900b4f6fd74f56
merged_by: keenan
merged_at: 2026-12-09T21:44:12Z
---
Part of #471. The forge now runs `0d6750455392`, so the validator accepts Pacafiles and this repository's two definitions can move off the old shape.

Both files gain the Pacafile header, the linux/amd64 guest, `build.shell`, the `spec.build.steps` list, a local `spec.output`, and move `CGO_ENABLED`/`GOMODCACHE`/`GOCACHE` from the single old `env:` into `spec.image.env`. The base reference and digest are unchanged.

Verified with `vole workflow check`, `go test ./ci/`, and a local `vole workflow run verify --memory 4G`: it built the new Pacafile and ran the full suite, including the race-enabled tests, inside that image.

`rg` for the next steps: Paca's own `.vole/images/verify.yaml` and `release.yaml` are still old-shape and need the same change before `parseLegacyImage` can be deleted.
