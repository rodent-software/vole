---
author: rodent-reviewer
created: 2026-12-29T01:00:19Z
reply_to: ""
head: 6347abfc1098e24ea252474e15c052b302e697ff
path: server/ssh/server.go
side: new
line: 688
blob: d8ff5cf053387aa143d79c640e7e510735710946
---
Automated review for head `1f59e5f6cda1` (Blocking).

Renaming the SSH verb from `vole-workflow-library` to `vole-job-definition-library` without accepting both spellings breaks compatibility in both directions: an existing `vole` CLI running `workflow check` or a local `uses:` run against an upgraded server now gets an unknown-command rejection, and a new client against an older server fails because the old server does not know the new verb. The repository already preserves wire-command aliases elsewhere (for example `account`/`user` in `cmd/vole/admin.go`). Keep accepting `vole-workflow-library` as an alias on the server and/or keep sending the old verb from the client until the compatibility window ends.
