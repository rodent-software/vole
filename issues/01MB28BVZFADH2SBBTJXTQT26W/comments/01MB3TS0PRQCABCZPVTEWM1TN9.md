---
author: keenan
created: 2026-12-30T15:58:21Z
reply_to: ""
kind: ""
severity: ""
head: ""
---
Closing as obsolete: the library pin-update feature (vole library consumers/pin-update, .vole/dependencies.yaml declarations, the server SSH verbs, and related rate limits/audit logic) was removed in change #689 / main commit 5c4f507a. Shared job definition pins are now updated through ordinary branches and change requests in the consumer repository, under its normal ACLs, checks, path rules, reviews, and approvals.
