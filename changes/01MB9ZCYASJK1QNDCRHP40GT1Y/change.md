---
title: "Expand browser and visual coverage for overview and issues"
state: merged
author: keenan
base: main
head: d58d050a340b64e60bb2d42e1ccac211bb9c813a
head_ref: feat/ui-coverage
created: 2027-01-02T01:14:35Z
merged_base: c42e015ec3333ea106293b282fdd4eeedad2f9a0
merged_head: d58d050a340b64e60bb2d42e1ccac211bb9c813a
merged_by: keenan
merged_at: 2027-01-02T01:27:46Z
---
Adds four more committed visual baselines and three functional browser checks:

- Repository overview (README plus recent commits/issues/changes/contributors)
- Issue detail with description, labels, assignees, and comment
- Mobile issue list
- Mobile change-request Files tab with inline finding

Also checks that the mobile issue list and issue detail do not overflow horizontally. The capture artifact and `visual-report.md` now cover all eight curated states.
