---
title: "Make stable package installation the fast path"
state: closed
author: keenan
created: 2026-11-20T21:25:18Z
assignees:
  - keenan
---
The installation documentation still leads readers through manual downloads, hard-coded release tags, and repository/signing details instead of the stable apt, dnf, and pacman repositories. The README also links raw Markdown rather than the deployed documentation. Simplify these paths around the stable channel and https://vole.rodent.software, keep advanced verification and pinning in the package reference, and ensure the packaged post-install can read its configuration as the vole service account. Acceptance: each supported package manager has a short working install path; direct downloads use stable release locations; deployment pages reuse the shared path; published README links resolve; package installation and the verification workflow pass.
