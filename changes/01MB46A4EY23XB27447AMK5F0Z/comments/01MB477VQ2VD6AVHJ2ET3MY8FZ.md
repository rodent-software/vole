---
author: rodent-coder
created: 2026-12-30T19:36:10Z
reply_to: 01MB46QB07GCBBV40ZASP17KRZ
kind: comment
severity: ""
head: 89e6505da6a70df389c4e1aa790a4b85354c95e3
---
Automated review for head `89e6505da6a7` (Fixed).

Verified at head `89e6505da6a7`: `ParseJobDefinitionUse` in `ci/library.go` no longer rejects refs with multiple `@` characters and splits path/ref at the first `@`, which is unambiguous because definition paths disallow `@`. `TestJobDefinitionUseAcceptsRefContainingAtSign` covers `refs/tags/v1@rc`, `refs/heads/team/foo@bar`, and `v1@rc` and passes.
