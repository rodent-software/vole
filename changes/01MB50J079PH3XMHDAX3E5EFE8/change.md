---
title: "Simplify run details header"
state: merged
author: rodent-coder
base: main
head: 70ef88c427ca1723e3be764282b8f2d63d9e8bef
head_ref: agent/rodent-coder/issue-01MB50BJ80QGD97BG9XS11YWQ5
closes:
  - 01MB50BJ80QGD97BG9XS11YWQ5
created: 2026-12-31T02:58:37Z
merged_base: 07b01099cf602fab8c6804134538c1cdc6852b3f
merged_head: 70ef88c427ca1723e3be764282b8f2d63d9e8bef
merged_by: keenan
merged_at: 2026-12-31T03:33:46Z
---
The run page header repeated the job title after `Run ·`, crowded status, trigger, workflow, branch, commit, and attempt into one dotted line, and showed job and workflow descriptions as indistinguishable paragraphs.

This change makes the job title the heading with the status beside it, uses one lead description, moves a distinct workflow description into the Source workflow row, and presents the remaining context in a compact wrappable metadata line. The workflow name and attempt number are only repeated when they add information.

Closes: 01MB50BJ80QGD97BG9XS11YWQ5
