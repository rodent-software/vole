---
title: "Say why workflows have no expression language"
state: merged
author: keenan
base: main
head: 390e3404503477342ae434ef92e9ceb2729b7218
head_ref: ci/no-expressions
created: 2026-11-02T20:07:32Z
merged_base: e82bbe7ddc584dc54ee57c7ce3b97f933c9e9886
merged_head: 390e3404503477342ae434ef92e9ceb2729b7218
merged_by: keenan
merged_at: 2026-11-02T20:13:47Z
---
## What

Records the decision from #138 that the workflow format has no expression
language. `${{ }}` and a smaller interpolation syntax are non-goals; the shell is
the expression language and the event file is the context.

## Why

A template language would duplicate the shell and need its own parser, types,
functions, and escaping rules, validated on every push. It would also invite
untrusted event text — issue titles, comment bodies, manual inputs — into `run`,
where data becomes code. Secrets already arrive as environment variables; an
expression would make them easier to put in an argument or a log line.

The docs now say this where a reader meets it, with an example of reading a manual
input from `$VOLE_EVENT_PATH`. The stale claim that a printed secret reaches the
log is removed, because the runner masks delivered values.

## Checks

- `vole workflow check`
- `vole workflow run verify`
- `python3 scripts/check-links.py`
