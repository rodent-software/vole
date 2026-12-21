---
title: "Build Windows .vole/images Pacafiles in workflows"
state: merged
author: keenan
base: main
head: f7b5f921dc62873fd85f90c37914147810f48bc3
head_ref: windows-image-builds
closes:
  - 01MAB2GZREXVMCSDGKQ82B45V1
created: 2026-12-21T01:16:45Z
merged_base: 41de298b216c4f1a4c7f2b94c059534b4588f767
merged_head: f7b5f921dc62873fd85f90c37914147810f48bc3
merged_by: keenan
merged_at: 2026-12-21T01:20:47Z
---
This is the image-file slice stacked on the Windows execution change. It makes `.vole/images` Pacafiles build in a Windows guest instead of taking the macOS-style path.

Changes:
- Windows image definitions default to `cmd /c` when no shell is set; POSIX definitions keep `/bin/sh -c`.
- Image build steps run with a Windows work directory default, omit `--user`, skip `/bin/sync`, and use `--network nat` for bridge networking.
- Windows definitions reject guest user selection and explicitly refuse `build.vtpm` rather than silently ignoring it (the pinned Paca parser dependency does not expose that field yet).
- Documented Windows base-image preparation and Windows Pacafile rules in `docs/images.md` and `docs/workflows.md`.
- Added fake-Paca coverage for the Windows build command line, commit path, image env, and validation refusals.

Verified with `go test ./ci/... ./cmd/vole`, `go run ./cmd/vole workflow check`, `gofmt`, and `git diff --check`. A live Windows Hyper-V smoke test is still required for end-to-end execution.
