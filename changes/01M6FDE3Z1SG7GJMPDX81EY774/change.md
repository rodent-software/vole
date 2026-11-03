---
title: "Say who can start a job through assignment"
state: open
author: keenan
base: main
head: f24c4142530d83b5725495db874729d562da0a56
head_ref: 01M6FD3KEDBMRM45HK0MCM1TTJ-agent-docs-wording
created: 2026-11-03T00:37:36Z
---
The agent example said to rely on assignment because it "requires triage", but triage includes the issue's own author, so any contributor can assign their own issue to the agent. The page now says assignment needs the same author filter as a comment, which is what the code does: canTriage is maintain or the issue's author.
