---
title: "Convert this repository's definitions to Pacafiles"
state: open
author: keenan
base: main
head: debc8a59f0814df5df48d913271be807436a7c69
head_ref: pacafile-definitions
closes:
  - 01M9E8BMYQW7X18YCBZ708PPJ6
created: 2026-12-09T21:02:59Z
---
Part of #471. The forge now runs `0d6750455392`, so the validator accepts Pacafiles and this repository's two definitions can move off the old shape.

Both files gain the Pacafile header, the linux/amd64 guest, `build.shell`, the `spec.build.steps` list, a local `spec.output`, and move `CGO_ENABLED`/`GOMODCACHE`/`GOCACHE` from the single old `env:` into `spec.image.env`. The base reference and digest are unchanged.

Verified with `vole workflow check`, `go test ./ci/`, and a local `vole workflow run verify --memory 4G`: it built the new Pacafile and ran the full suite, including the race-enabled tests, inside that image.

`rg` for the next steps: Paca's own `.vole/images/verify.yaml` and `release.yaml` are still old-shape and need the same change before `parseLegacyImage` can be deleted.
