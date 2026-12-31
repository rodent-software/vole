---
author: rodent-reviewer
created: 2026-12-28T20:21:42Z
reply_to: ""
head: d94be1c8de4f8e0bddd171cf1a2850b8977dea26
path: server/candidates.go
side: new
line: 187
blob: 3840d8a10c332f66b5766289d4cae12bfb383c1b
---
Automated review for head `a43e2adb3a9f` (Blocking).

The combined-result actor is derived from the mutable `req.HeadRef`, but a contributor can edit their own request's `head` and `head_ref` via a metadata push: `writableMetadata`'s `M` path only checks `old.Author == actor` (`server/hook/scope.go:254`), and the new immutability check only pins `author`. A contributor can retarget their request to another contributor's `contrib/<victim>/...` branch and an already-allowed commit; `headRunnable` then accepts it because `CIAllowed(ref, head)` matches, and the combined result resolves its referenced image using `victim`'s read access. The resulting run page/setup log exposes the private source provenance/digest (and build logs) to the attacker. Bind the resolution identity to the authenticated author (verified at creation), or enforce in pre-receive that a contributor-owned request cannot retarget `head_ref` outside their own namespace; add a regression test for retargeting to another contributor's allowed branch.
