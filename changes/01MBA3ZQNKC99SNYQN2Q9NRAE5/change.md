---
title: "Add branch filtering to workflow-run triggers"
state: merged
author: keenan
base: main
head: 50f1bc7a4210f85edf1ad6c841638df4b116820c
head_ref: feat/workflow-run-branch-filter
created: 2027-01-02T02:34:45Z
merged_base: 95435603143781f083da6ed42ebbc96e1440eae5
merged_head: 50f1bc7a4210f85edf1ad6c841638df4b116820c
merged_by: keenan
merged_at: 2027-01-02T02:41:48Z
---
Adds `on.workflow-run.branches` with the same glob and leading `!` exclusion rules as `on.push.branches`. The producer run's branch is carried into event matching before queueing, so a consumer can declare `branches: ["*", "!main"]` to avoid queueing on main pushes. Tag-triggered producers have no branch and do not match a branch filter; an omitted list matches all, and an explicit empty list matches none.

This is the server/trigger support needed before the UI Review workflow can use the filter.
