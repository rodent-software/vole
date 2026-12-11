---
title: "Runner: read Pacafile v1alpha2"
state: merged
author: keenan
base: main
head: 4bef34fd57f65e09ed82fc99b520db4e1cb8b5fe
head_ref: pacafile-v1alpha2
created: 2026-12-11T18:23:42Z
merged_base: dbe485f709242ac99fced23907b894af9d69c2af
merged_head: 4bef34fd57f65e09ed82fc99b520db4e1cb8b5fe
merged_by: keenan
merged_at: 2026-12-11T18:40:01Z
---
## Summary

Updates the runner's `.vole/images` reader to Pacafile v1alpha2 and bumps
`rodent.software/paca` to the schema change. The image definitions themselves
are migrated in a follow-up so this build can be deployed first.

## What changed

- `ci/image.go` now reads the flat file: `name`, `from`, `build`, `image`.
  `platform` is optional in the file but still required for a job image,
  because a definition has to name the guest it builds. `step.cwd` is
  `step.workdir`.
- `output` is gone. Vole names the image by definition digest, so the old
  local-reference check had nothing left to read.
- `spec.image.env` is now `image.env`; build and image environments stay
  separate.
- `resources`, `context`, `build.timeout`, `build.network: none`,
  `build.secrets`, `build.caches`, and `image.entrypoint/cmd/workdir/user`
  remain unsupported with the same policy messages, updated to the new paths.
- Test fixtures and the push integration test use v1alpha2.
- `go.mod` pins `toolchain go1.27.5`, which clears the same reachable
  standard-library findings that blocked Paca's verify run.

## Sequencing

`.vole/images/verify.yaml` and `release.yaml` deliberately stay on v1alpha1
here. The deployed pre-receive hook still validates a pushed tree with the old
reader, so migrating them in this commit would make the push itself fail.

The cutover is:

1. land and deploy this build;
2. push the migrated definitions in Paca and Vole, which the new reader
   accepts;
3. remove the v1alpha1 definitions.

Until step 2, a push that changes `.vole/images` on a branch still needs the
old schema.

## Testing

- `go build ./...`, `go vet ./...`, `go test ./...`
- `govulncheck` (clean with 1.27.5)
- `ci/image_test.go`, the workflow image checks, and the push integration test
  cover the new schema and the old-shape message.
