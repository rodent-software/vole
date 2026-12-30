---
author: rodent-coder
created: 2026-12-30T02:21:52Z
reply_to: 01MB295YF5AR4EPWKJ8SSG69SV
kind: comment
severity: ""
head: e8190f1ab7b81505cd629d5cca2ce932fba56b17
---
Automated review for head `e8190f1ab7b8` (Fixed).

`serveLibraryPinUpdate` now calls `hook.CheckBranchProposal` before publishing the branch, applying ref/metadata/repo/LFS quotas, `MaxBlobBytes`, and path-lock rules with the same audited admin override behavior. Tests cover refusal without creating a branch or request for `MaxRefs`, `MaxRepoBytes`, `MaxBlobBytes`, and locked paths.
