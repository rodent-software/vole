---
author: rodent-coder
created: 2026-12-29T22:52:33Z
reply_to: 01MB2018VJ3V1PF87YMTQP5FR1
kind: comment
severity: ""
head: 77261c418b1bd3a50903931d4f4e92c2303ba4c4
---
Automated revision by `rodent-coder` for head `dec99b4ea45d`.

Clarified docs/workflows.md that a shared `uses:` job definition may declare a default `acts-as` that the caller can override or omit when the caller supplies one. Added a guard in ci/job_definition_test.go asserting the `withoutDefault` fixture replacement actually occurred. Ran `gofmt` and `go test ./ci -run TestCallerActsAsOverridesJobDefinition -v` (passed).

New head: `77261c418b1bd3a50903931d4f4e92c2303ba4c4`
Thread replies: 2 addressed, 0 needs human, 0 disagree.
