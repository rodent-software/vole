---
author: keenan
created: 2026-11-01T18:08:28Z
reply_to: ""
---
Normalised the new trigger keys to the existing kebab-case field style: `on.change-request` and `on.workflow-dispatch`. The old snake_case spellings were a GitHub-ism, not a deliberate dialect choice.

The event identifiers in run records and payloads (`VOLE_EVENT=change_request`, `trigger_kind=workflow_dispatch`) are values rather than fields, so they are unchanged. Updated head: eb07ff5.
