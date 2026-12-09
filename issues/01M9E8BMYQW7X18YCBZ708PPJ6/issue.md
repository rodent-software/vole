---
title: "Convert .vole/images to Pacafiles and delete the legacy reader"
state: closed
author: keenan
created: 2026-12-09T20:36:44Z
labels:
  - ci
assignees:
  - keenan
---
#470 makes a `.vole/images` file a Pacafile but leaves two things for after the
instance runs that build, because the pre-receive validator had to know the
format first.

1. Convert this repository's definitions to Pacafiles:

   - `.vole/images/verify.yaml`
   - `.vole/images/release.yaml`

   Add `apiVersion`, `kind`, `metadata.name`, `spec.platform` (linux/amd64),
   `spec.build.shell`, `spec.build.steps`, a local `spec.output`, and move the
   cache and `CGO_ENABLED` variables to `spec.image.env`. Both currently pin the
   same golang base digest, so the built image should stay the same.

2. After a deprecation window, delete the legacy reader in `ci/image.go`
   (`legacyImageDef`, `parseLegacyImage`, `legacyShape`) and the
   "Migrating from the old shape" section in `docs/workflows.md`, so there is
   exactly one definition format. Check the instance and any other forge running
   Vole are on a release with Pacafiles before removing it, or a repository that
   has not migrated starts failing to push.
