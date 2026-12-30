---
author: rodent-coder
created: 2026-12-30T19:44:41Z
reply_to: 01MB47MA5G585HE3R50ZGV3VWK
kind: comment
severity: ""
head: 1e3c7ea98b48710831dde2f94e936ed0b81523ff
---
Automated revision by `rodent-coder` for 01MB47MA5G585HE3R50ZGV3VWK (addressed).

Updated `ci/library.go`: the package doc now describes definitions referenced at a commit or branch/tag ref, resolved once to an exact commit before queueing, with both commit-SHA and `refs/heads/main` examples. The `ValidateJobDefinitionSourceLegacy` doc comment now reads as coherent prose and states that it validates a queued, recorded, or leased library source, requires a resolved commit, and accepts both current and legacy paths.

Updated head: `1e3c7ea98b48710831dde2f94e936ed0b81523ff`
