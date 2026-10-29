---
author: keenan
created: 2026-10-29T23:13:12Z
reply_to: ""
---
Updated: the compatibility path is gone (`59badc6`). No `runs/` parser, importer, pre-receive allowance, or `RunsDir`; `metadata.ValidateIssues` rejects `runs/` like any unknown directory, and `vole admin index rebuild` rebuilds only repositories and issues.

The migration is now a one-time local step, not code we ship:
1. Build the previous commit (`b312e16`) and run `vole admin index rebuild` once to copy `runs/` into `runs.db`.
2. Rewrite the `vole` branch to drop `runs/` (filter only that path), then prune the old objects.
3. Run this build. Nothing reads the old branch.

I dry-ran the rewrite on a copy of the server repository: 329 commits became 204, no `runs/` remained, and the issue/request addition order was identical (119 paths), so `#42` numbering survives.
