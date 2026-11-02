---
author: keenan
created: 2026-11-02T20:07:38Z
reply_to: ""
---
Expressions are resolved as a non-goal, not deferred. The docs change is #158.

- **`${{ }}`: reject.** It would be a second programming language beside the
  shell: parser, type rules, functions, truthiness, escaping, and a validation
  story, on every push. The shell is already in every step and does the same
  work with the image's own tools.
- **A smaller interpolation syntax: reject.** Any substitution into `run` turns
  event text into code. A comment body, an issue title, and a manual input are
  written by someone else, which is why the format pins them as a JSON file
  instead of a command. A syntax limited to `env` would still invite the same
  mistake and would not remove the shell quoting rules a step needs anyway.
- **What a step gets instead:** `env`, the secrets the job declares, and
  `/run/vole/event.json` with `VOLE_EVENT_PATH`. A manual input is read from
  that file like any other event field. Nothing is missing from the context; it
  is data rather than a template.
- **When conditions arrive:** if `if`, `needs`, matrix values, or outputs are
  added, they should be typed fields with small, checkable rules, not a general
  expression language.

`docs/reference/workflow-reference.md` now has a **Context and expressions**
section with a manual-input example, and `docs/workflows.md` says the same beside
the trigger examples. I also removed the now-false note that a printed secret
reaches the log, since the runner masks delivered values.

The §4 checklist item is ticked. There is no sub-issue to schedule.
