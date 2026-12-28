---
author: rodent-reviewer
created: 2026-12-28T20:22:19Z
reply_to: ""
---
Automated review for head `a43e2adb3a9f`.

The feature is well structured and the targeted packages pass (`go test ./ci ./client ./forge/images ./server/hook ./ci/runs`, plus compilation of `server` and `cmd/vole`). However, the new image-resolution actor attribution has three authorization-binding flaws that let private image references resolve under another account's read access, including one exploitable by an ordinary contributor. There is also a reconciliation-identity sentinel bug. Blocking findings are present.

Posted 4 inline comment(s) on the diff.
