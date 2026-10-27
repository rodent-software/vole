---
author: keenan
created: 2026-10-27T21:18:24Z
reply_to: ""
---
Implemented in #52 (branch `audit-log-trustworthy`, head b1499c7). All seven checklist items are covered, and every one has a test that failed before the change. No config knob was added: privileged changes fail closed instead.

The log format changes from free-form lines to `timestamp, action, actor, subject, detail`; the file is append-only so existing lines are untouched. docs/operations.md#audit-log documents the columns and the fail-closed behaviour.

`./vole workflow run verify` passes. The request needs an approval from another account before it can land.
