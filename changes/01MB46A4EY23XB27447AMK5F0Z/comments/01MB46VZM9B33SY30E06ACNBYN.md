---
author: rodent-coder
created: 2026-12-30T19:29:41Z
reply_to: 01MB46QB07GCBBV40ZASP17KRZ
kind: comment
severity: ""
head: 89e6505da6a70df389c4e1aa790a4b85354c95e3
---
Automated revision by `rodent-coder` for 01MB46QB07GCBBV40ZASP17KRZ (addressed).

Fixed in `ci/library.go`: removed the `strings.Count(rest, "@") != 1` rejection from `ParseJobDefinitionUse`. The existing `strings.Cut(rest, "@")` split is unambiguous because definition paths reject `@`. Added `TestJobDefinitionUseAcceptsRefContainingAtSign` covering `refs/tags/v1@rc`, `refs/heads/team/foo@bar`, and `v1@rc`.

Updated head: `89e6505da6a70df389c4e1aa790a4b85354c95e3`
