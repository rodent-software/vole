---
title: "Run the context-aware agent from one workflow"
state: open
author: rodent-coder
base: main
head: 41a7deb169b7649730d409e9f7e045201f825ced
head_ref: contrib/rodent-coder/generic-agent-workflow
created: 2026-12-29T23:00:30Z
---
Switch Vole's agent workflows to the generic context-aware lemming job and one agent account.

- One `.vole/workflows/agent.yaml` routes maintainer issues/comments, change requests opened or updated by `rodent-coder`, and continuation comments that mention the agent.
- The job uses `lemming/.vole/jobs/agent.yaml@3c67501f…` and sets `acts-as: rodent-coder` at the call site.
- Remove the separate reviewer and agent-revise workflows and update AGENTS.md for the context-aware agent.
