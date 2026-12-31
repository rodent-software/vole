---
title: "Stop triggering the agent once per review finding"
state: merged
author: keenan
base: main
head: 515dc2b60ef4bfce4dd48bb91cd7d25964b4ea67
head_ref: fix/agent-finding-trigger
created: 2026-12-31T05:24:56Z
merged_base: 946008c027243cb9b9003c3cadf28b04f94ee95b
merged_head: 2301673930f058a71314444b2fe24302227aeffa
merged_by: keenan
merged_at: 2026-12-31T06:41:12Z
---
The comment trigger matched every finding comment because kinds is an OR-alternative beside mentioned and replied-to. A review that posts several findings queued a run per finding, which made latest-wins concurrency cancel the earlier queued or running work and spend agent tokens twice. Remove the finding-kind trigger and rely on the reviewer's single summary handoff mention (include-self keeps the single-account case working).
