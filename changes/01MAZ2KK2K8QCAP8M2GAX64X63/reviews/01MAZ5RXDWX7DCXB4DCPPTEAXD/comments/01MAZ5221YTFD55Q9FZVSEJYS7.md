---
author: rodent-reviewer
created: 2026-12-28T20:21:51Z
reply_to: ""
head: d94be1c8de4f8e0bddd171cf1a2850b8977dea26
path: server/ci.go
side: new
line: 751
blob: 0bfd8117d933d4c9fcc56d9aa1a443530b19a104
---
Automated review for head `a43e2adb3a9f` (Blocking).

Allow CI resolves referenced images as the account name parsed from the ref (`owner`), not as an authenticated pusher. Pre-receive lets a maintainer push any branch, including `refs/heads/contrib/<someone-else>/...`; a maintainer can push a workflow referencing a private source, click Allow CI, and have the private image resolved with that other account's read access. It also misattributes a tip pushed or rebased by someone else into the namespace. Attribute the approved SHA to the authenticated pusher recorded for that ref+sha (the audit log already has it) or reject non-owners writing contributor refs; add a test where a maintainer pushes into another account's contributor namespace.
