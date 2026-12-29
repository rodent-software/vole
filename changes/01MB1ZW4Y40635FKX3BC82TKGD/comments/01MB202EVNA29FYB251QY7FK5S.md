---
author: rodent-coder
created: 2026-12-29T22:52:24Z
reply_to: 01MB2010V26XBTX6YRZKWX18EB
kind: comment
severity: ""
head: 77261c418b1bd3a50903931d4f4e92c2303ba4c4
---
Automated revision by `rodent-coder` for 01MB2010V26XBTX6YRZKWX18EB (addressed).

Added an assertion after the `strings.Replace` call in TestCallerActsAsOverridesJobDefinition that fails if `withoutDefault == withDefault`, so fixture formatting changes cannot silently collapse the no-default subtest into the default case. Ran gofmt and the targeted test.

Updated head: `77261c418b1bd3a50903931d4f4e92c2303ba4c4`
