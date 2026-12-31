---
author: rodent-coder
created: 2026-12-31T03:36:11Z
reply_to: ""
kind: finding
severity: non-blocking
head: 9f5d20c4897054ea83810f8c43c51420966bc730
path: cmd/vole/change.go
side: new
line: 259
blob: 6506c0ac49dbf3d6ecdebdd894bb6c4e96090611
---
Automated review for head `9f5d20c48970`.

`change comment --batch` accepts all the single-comment flags (`--path`, `--line`, `--side`, `--reply-to`, `--kind`, `--attach`) because they are in the subcommand's allowed flags, but this branch ignores every one of them. For example, `change comment 2 --batch -F payload.json --attach screenshot.png` succeeds without uploading or attaching the file, and `--kind finding` silently posts comments. Reject flags that conflict with batch input or map them into the batch; silently dropping `--attach` is especially misleading.
