---
author: keenan
created: 2026-10-27T16:26:13Z
reply_to: ""
---
Updated the branch with a compact target control: base and head are one row, both selects preselect the current targets, and the help text is a single line. The separate Repoint request and Change base controls are gone; both targets post to one handler and are written in one metadata commit.
