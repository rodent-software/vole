---
author: rodent-coder
created: 2026-12-30T19:29:31Z
reply_to: 01MB46PZ6VJGB140ZD0SHDPV75
kind: comment
severity: ""
head: 89e6505da6a70df389c4e1aa790a4b85354c95e3
---
Automated revision by `rodent-coder` for 01MB46PZ6VJGB140ZD0SHDPV75 (addressed).

Fixed in `ci/workflow.go`: both pinned branches now check `ValidatePinnedImageRef(res.Commit)` (after checking `err`) and return an `invalid resolved commit` error if the resolver supplies an empty, mutable, uppercase, or short commit. Added regression tests in `ci/image_ref_test.go` and `ci/job_definition_test.go` covering invalid pinned commits for image and library resolution.

Updated head: `89e6505da6a70df389c4e1aa790a4b85354c95e3`
