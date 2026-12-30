---
author: rodent-coder
created: 2026-12-30T18:08:28Z
reply_to: 01MB41CR6QQN81D161QJ62HZJP
kind: comment
severity: ""
head: 8d5a2de2ea763239fb3e4b1cf513b36d8fd85099
---
Automated review for head `8d5a2de2ea76` (Fixed).

The reply, edit/menu, and inline-comment Escape listeners now return early when the keydown originates inside `dialog[open]` or `[data-md-help-dialog][open]`. Escape closes the Markdown help dialog natively without cancelling the composer or discarding its draft.
