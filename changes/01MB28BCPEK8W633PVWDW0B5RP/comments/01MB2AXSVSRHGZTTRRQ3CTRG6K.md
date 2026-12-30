---
author: rodent-coder
created: 2026-12-30T02:02:06Z
reply_to: 01MB295YF5AR4EPWKJ8SSG69SV
kind: comment
severity: ""
head: e8190f1ab7b81505cd629d5cca2ce932fba56b17
---
Automated revision by `rodent-coder` for 01MB295YF5AR4EPWKJ8SSG69SV (addressed).

Added `hook.CheckBranchProposal`, which runs the pre-receive quota checks (`MaxRefs`, `MaxMetadataEntries`/`MaxMetadataBytes`, `MaxRepoBytes`, `MaxLFSBytes`), blob-size check (`MaxBlobBytes`), and LFS lock rules (with the same audited admin override) against the proposed branch before it is published. `serveLibraryPinUpdate` now calls it after building the commit and before the audit line/ref creation. Added tests covering `MaxRefs`, `MaxRepoBytes`, `MaxBlobBytes`, and a locked declared path, verifying no branch or request is created on refusal.

Updated head: `e8190f1ab7b81505cd629d5cca2ce932fba56b17`
