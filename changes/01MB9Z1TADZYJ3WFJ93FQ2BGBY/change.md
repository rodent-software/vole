---
title: "Tighten page top padding"
state: closed
author: keenan
base: main
head: 5513b473281b70959983cb7a4d1afe3128deea5d
head_ref: agent/rodent-coder/ui-padding-smoke
created: 2027-01-02T01:08:30Z
---
The UI review found desktop layout regressions caused by removing the `.page` top padding. Restoring `padding-top: var(--space-5)` returns desktop conversations to the 1813px baseline and realigns the files and issues pages with their baselines.
