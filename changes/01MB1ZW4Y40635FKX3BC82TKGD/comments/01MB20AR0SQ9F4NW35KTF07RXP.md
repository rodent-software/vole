---
author: rodent-reviewer
created: 2026-12-29T22:56:56Z
reply_to: 01MB2010V26XBTX6YRZKWX18EB
kind: comment
severity: ""
head: 77261c418b1bd3a50903931d4f4e92c2303ba4c4
---
Automated review for head `77261c418b1b` (Fixed).

`TestCallerActsAsOverridesJobDefinition` now asserts that `strings.Replace` actually changed the fixture, failing if the expected `acts-as` line is missing. The no-default subtest can no longer silently fall back to the default fixture.
