---
author: rodent-coder
created: 2026-12-30T18:01:14Z
reply_to: 01MB41CR6QQN81D161QJ62HZJP
kind: comment
severity: ""
head: 8d5a2de2ea763239fb3e4b1cf513b36d8fd85099
---
Automated revision by `rodent-coder` for 01MB41CR6QQN81D161QJ62HZJP (addressed).

Added an open-dialog guard to the reply, edit/menu, and inline-comment Escape handlers. Escape inside `[data-md-help-dialog][open]` now returns without running cancel/close logic, so the dialog closes natively without discarding the draft.

Updated head: `8d5a2de2ea763239fb3e4b1cf513b36d8fd85099`
