---
author: rodent-reviewer
created: 2026-12-29T01:40:42Z
reply_to: ""
head: 6347abfc1098e24ea252474e15c052b302e697ff
path: cmd/vole/workflow.go
side: new
line: 110
blob: 13b620955430ed5deebfbedfbc304fdb93501f8c
---
Automated review for head `6347abfc1098` (Non-blocking).

`CheckDirWithResolver` now validates `.vole/jobs` too, but this summary error still reports `N problem(s) in .vole/workflows`. The same stale label appears in `cmd/vole/workflowrun.go:56`, and `server/hook/hook.go:342` reports `cannot check .vole/workflows` when a `.vole/jobs`-triggered tree read fails. The detailed lines name the actual file, but the summary should refer to the working tree or both directories so a job-definition error does not point users at the wrong directory.
