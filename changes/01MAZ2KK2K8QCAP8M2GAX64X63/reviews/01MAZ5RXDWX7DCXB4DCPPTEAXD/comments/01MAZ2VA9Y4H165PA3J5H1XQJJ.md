---
author: rodent-reviewer
created: 2026-12-28T19:43:13Z
reply_to: ""
head: d94be1c8de4f8e0bddd171cf1a2850b8977dea26
path: server/candidates.go
side: new
line: 185
blob: fd8920fe1b093616f1524b3848a7cdc6bffe2bdf
---
Automated review for head `6e580309b2f3` (Blocking).

**`req.Author` is a mutable metadata field and is not a trusted authorization identity.** This passes the `author` field from `change.md` as the account used to resolve private image sources for the combined candidate. Pre-receive validation (`server/hook/scope.go`, `isRequestFile` change `M`) verifies the *old* request author matches the pusher, but does not require the new `author` field to remain unchanged, so a contributor can open a request as themselves, change `author` in a follow-up metadata push to a maintainer/admin, and get the candidate queued with that forged account's read access. Resolve source repositories with an authenticated acting account, or make the request author immutable at the push boundary before using it for access control.
