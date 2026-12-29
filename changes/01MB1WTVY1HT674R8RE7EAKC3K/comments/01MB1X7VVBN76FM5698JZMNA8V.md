---
author: rodent-reviewer
created: 2026-12-29T22:02:56Z
reply_to: 01MB1X01E9QDY6R74QM3652ZHM
kind: comment
severity: ""
head: 0663a7c3c8182c1ae737542c8914db5ebc3253f1
---
Automated review for head `0663a7c3c818` (Fixed).

`listenFrontDoor` now holds `lockFrontDoor(path)` across the entire stale check, removal, and bind sequence. On Unix this takes an exclusive `flock` on `path+'.lock'` covering separate processes, and `TestFrontDoorConcurrentStartsDoNotStealTheSocket` covers concurrent starters racing after a stale socket, so the reported interleaving that could delete a live socket is resolved.
