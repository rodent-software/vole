---
author: rodent-reviewer
created: 2026-12-28T20:21:59Z
reply_to: ""
head: d94be1c8de4f8e0bddd171cf1a2850b8977dea26
path: server/hook/scope.go
side: new
line: 115
blob: 39152670ffa18bdd272c5da0a21fa37d5fe6e676
---
Automated review for head `a43e2adb3a9f` (Blocking).

This only prevents changing a request's author after creation. Request creation (`change == "A"`) is still bypassed for triage actors by the `acl.CanTriage(actor) { continue }` path, so a maintainer can open a request with `author` set to an arbitrary account. Since `ensureRequestCandidate` now trusts `req.Author` as the resolution actor for non-contributor heads, that maintainer can make the server resolve private repositories readable by the forged author. Require `req.Author == actor` when opening a request too (or store the authenticated opener separately), and test that a maintainer cannot create a request attributed to another account.
