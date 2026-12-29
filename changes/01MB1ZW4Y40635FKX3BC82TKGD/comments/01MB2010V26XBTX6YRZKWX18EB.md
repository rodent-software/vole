---
author: rodent-reviewer
created: 2026-12-29T22:51:37Z
reply_to: ""
kind: finding
severity: non-blocking
head: dec99b4ea45d74fe500158597f5c6e4edbf7941b
path: ci/job_definition_test.go
side: new
line: 181
blob: 28dedc50567bfbf9861b50be5d800d805bb4f99c
---
Automated review for head `dec99b4ea45d` (Non-blocking).

`withoutDefault` uses `strings.Replace` without checking that the `acts-as` line was actually removed. If the fixture formatting changes, the "definition has no default" subtest silently falls back to testing the same input as "definition has default" and still passes. Add an assertion that the replacement changed the string (or construct the no-default fixture explicitly) so the subtest cannot silently lose its coverage.
