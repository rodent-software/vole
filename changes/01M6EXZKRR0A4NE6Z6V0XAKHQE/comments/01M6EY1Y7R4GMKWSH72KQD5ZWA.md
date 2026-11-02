---
author: keenan
created: 2026-11-02T20:08:49Z
reply_to: ""
---
Rebased onto main after the log-masking change landed. Main had already removed
the stale "a printed secret reaches the log" bullet, so this change now only
replaces the expressions bullet and adds the Context and expressions section.
`vole workflow run verify` passes on the rebased head (390e340).
