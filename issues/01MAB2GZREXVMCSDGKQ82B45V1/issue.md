---
title: "Build Windows .vole/images Pacafiles in workflows"
state: closed
author: keenan
created: 2026-12-21T01:12:46Z
labels:
  - ci
assignees:
  - keenan
---
The image-file path still builds every non-Linux image like macOS: it defaults to /bin/sh, passes --user root, runs /bin/sync, and ignores Windows-specific Pacafile policy.

Work:
- Make image-file builds platform-aware: default Windows shell cmd /c, omit --user on Windows, use C:\ Windows workdir defaults, map bridge networking to nat, and rely on Paca's Windows image commit to flush/stop instead of running /bin/sync.
- Validate Windows Pacafile policy at push/workflow check: reject guest user selection on Windows; handle build.vtpm by supporting it (--vtpm and output config) or refusing it explicitly.
- Update docs/workflows.md, docs/images.md, and tests for Windows image definitions.

Acceptance:
- A windows/amd64 image-file Pacafile builds in a Windows guest through the runner and is committed under the definition digest.
- Windows build steps use cmd /c by default and do not receive --user or /bin/sync.
- Unsupported Windows build options fail validation before a VM starts.
- Fake-Paca tests cover the Windows build command line and commit path.
