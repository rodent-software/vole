---
title: "Add event filters for coding agent workflows"
state: merged
author: keenan
base: main
head: 727df38613897e6ffd56e1df05a2f674174bf547
head_ref: ci/workflow-triggers
created: 2026-11-01T20:30:22Z
merged_base: eb07ff5696e0d83201215966e3ea1e6a24467581
merged_head: 727df38613897e6ffd56e1df05a2f674174bf547
merged_by: keenan
merged_at: 2026-11-01T20:34:10Z
---
## Why

A coding agent should run when someone asks for it, not on every comment. An
event trigger can currently select an action but not who the event addresses or
who caused it, so an agent workflow either runs too often or needs a shell check
that cannot stop the run from being queued.

## What changes

- `mentioned`, `replied-to`, and `assigned-to` select events that address an
  account.
- `author.name` and `author.role` limit who can trigger the workflow.
  `author.role: maintain` keeps contributors and readers out.
- Issue events gain `assigned`, and event payloads carry mentions, reply authors,
  and assignee changes.
- Mention parsing is shared and ignores code samples, email addresses, and URLs.
- `author` can be written as one account or a list as shorthand for
  `author.name`.

```yaml
on:
  comment:
    types: [created]
    mentioned: [coding-agent]
    replied-to: [coding-agent]
    author:
      role: maintain
```

## Checks

- `vole workflow check`
- `vole workflow run verify`

## Related

Part of #138 (workflow format gaps). This does not close it.
