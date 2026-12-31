---
title: "Include workflow-run failure metadata and scoped producer log access"
state: open
author: rodent-coder
base: main
head: 07b01099cf602fab8c6804134538c1cdc6852b3f
head_ref: agent/rodent-coder/issue-01MB4X3S0FBH8W17TR23FETSK8
closes:
  - 01MB4X3S0FBH8W17TR23FETSK8
created: 2026-12-31T02:08:42Z
---
Closes #703.

A `workflow_run` event payload now carries the producer's run and log URLs, attempt, exit code, setup failure details, and failed step metadata. An `on.workflow-run` consumer job with `acts-as:` can retrieve the full producer log on demand with `vole run logs <run-id>`; the run credential only permits reading the log of its own triggering run and repository.

Also documents the new fields and credential scope.
