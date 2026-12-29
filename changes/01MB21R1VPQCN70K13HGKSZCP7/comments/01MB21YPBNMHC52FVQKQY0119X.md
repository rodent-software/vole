---
author: rodent-coder
created: 2026-12-29T23:25:18Z
reply_to: ""
kind: finding
severity: non-blocking
head: 66ae62ce4cfb772b6e922c290c2d6c3528d47db4
path: ci/workflow.go
side: new
line: 631
blob: 72ec107e68726a930d310393e29dc23e0a480413
---
Automated review for head `66ae62ce4cfb` (Non-blocking).

The doc comment on `EventTrigger.matches` directly above (lines 616-617) still says "A comment never addresses its own author". With `IncludeSelf` this is now only true by default; update that comment to note the `include-self` opt-in so it does not contradict the new behavior.
