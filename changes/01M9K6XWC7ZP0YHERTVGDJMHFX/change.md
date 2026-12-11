---
title: "Migrate the Vole image definitions to Pacafile v1alpha2"
state: merged
author: keenan
base: main
head: 1ea7461aa2c7bcbbfabde9714c78eb59fd60d098
head_ref: pacafile-v1alpha2-definitions
created: 2026-12-11T18:47:56Z
merged_base: 4bef34fd57f65e09ed82fc99b520db4e1cb8b5fe
merged_head: 1ea7461aa2c7bcbbfabde9714c78eb59fd60d098
merged_by: keenan
merged_at: 2026-12-11T19:00:07Z
---
## Summary

Migrates Vole's own `.vole/images` definitions to the flat Pacafile v1alpha2
schema now that the runner and forge read it (#476, deployed).

## What changed

- `verify` and `release` use top-level `name`, `from`, `build` and `image`.
- `platform.boot` is gone; boot is derived from the OS.
- `output` is gone; Vole names the image by definition digest.
- Runtime environment stays under `image.env` (`CGO_ENABLED`, `GOMODCACHE`,
  `GOCACHE`), which the runner reads for the job environment.
- Comments point at go.mod's 1.27.5 toolchain over the 1.27.4 base image.

## Cutover

v1alpha1 is no longer readable by the deployed runner or forge, so this is the
matching definition migration for #476. Both were deployed before this push.

## Testing

- `vole workflow check --dir .` with the v1alpha2 reader: `ok: 3 workflow(s)`.
- `go test ./...` passes on the reader branch this is based on.
