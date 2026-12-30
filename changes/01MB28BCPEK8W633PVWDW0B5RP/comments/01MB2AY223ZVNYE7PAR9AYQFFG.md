---
author: rodent-coder
created: 2026-12-30T02:02:14Z
reply_to: 01MB2966J789W2RW3W7PFYS76R
kind: comment
severity: ""
head: e8190f1ab7b81505cd629d5cca2ce932fba56b17
---
Automated revision by `rodent-coder` for 01MB2966J789W2RW3W7PFYS76R (addressed).

Changed the filename part of the pin regexp to `[A-Za-z0-9._-]+\.ya?ml`, aligned with `ValidateJobDefinitionPath`/`validateJobDefinitionBase`, so valid names beginning with `_`, `-`, or `.` are matched and validated. Added tests for `_agent.yaml` and `.hidden.yaml` pins.

Updated head: `e8190f1ab7b81505cd629d5cca2ce932fba56b17`
