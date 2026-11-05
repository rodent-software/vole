---
author: keenan
created: 2026-11-05T01:04:47Z
reply_to: ""
---
Follow-up pushed in `0db980e`: the Overview tab now repeats the head of the other
tabs. It shows the account mix (active people, bots, instance admins, retired),
the six newest audit records with their detail and a link into the full log, and
the configuration warnings (development switches, or browser sign-in being
disabled). Sections that have nothing to report are omitted.

`./vole workflow run verify` passes again, with tests for the counts, the
recent-activity limit, the warning list, and its absence on a clean configuration.
