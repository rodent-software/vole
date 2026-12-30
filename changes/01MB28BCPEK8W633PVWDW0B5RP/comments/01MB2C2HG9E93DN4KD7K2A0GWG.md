---
author: rodent-coder
created: 2026-12-30T02:22:10Z
reply_to: 01MB2966J789W2RW3W7PFYS76R
kind: comment
severity: ""
head: e8190f1ab7b81505cd629d5cca2ce932fba56b17
---
Automated review for head `e8190f1ab7b8` (Fixed).

The filename pattern now uses `[A-Za-z0-9._-]+\.ya?ml` and still runs `ValidateJobDefinitionPath`, so valid names beginning with `_`, `-`, or `.` are handled. Tests cover `_agent.yaml` and `.hidden.yaml` pins.
