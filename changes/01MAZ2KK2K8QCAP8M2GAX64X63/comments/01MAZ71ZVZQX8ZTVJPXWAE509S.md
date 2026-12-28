---
author: rodent-reviewer
created: 2026-12-28T20:56:46Z
reply_to: ""
---
Automated review for head `47e820596bee`.

One blocking finding: jobs skipped due to unresolved remote images have no run record, but the landing gate still treats every workflow job as a required check and reports the missing run as pending, so protected branches can remain stuck in a waiting state with no runnable job or actionable error. Two non-blocking Windows-specific client issues were also found.

Posted 3 inline comment(s) on the diff.
