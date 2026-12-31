---
author: rodent-reviewer
created: 2026-12-28T19:43:04Z
reply_to: ""
head: d94be1c8de4f8e0bddd171cf1a2850b8977dea26
path: server/events.go
side: new
line: 583
blob: 7c18eca5da2f86ffe917e553d273adfec275ae75
---
Automated review for head `6e580309b2f3` (Blocking).

**Untrusted git commit author is used as the authorizing account for private image reads.** `payload.Sender` for issue/comment/change events comes from `c.Author`, which is the git commit author parsed from the metadata commit (see the `Sender: c.Author` assignments in this file). Git author fields are committer-supplied text and, as `docs/accounts-and-access.md` documents, are not authentication. A contributor who can push a comment or issue onto the metadata branch as themselves can set the commit author to a maintainer/admin name; `queuePayload` then passes that forged name as `queueSpec.actor`, so `images.Resolver` grants that account's read access to a private source repository. Use an authenticated identity captured for the metadata push/action (or restrict event-triggered remote image resolution to public repositories), not `payload.Sender`/`c.Author`.
