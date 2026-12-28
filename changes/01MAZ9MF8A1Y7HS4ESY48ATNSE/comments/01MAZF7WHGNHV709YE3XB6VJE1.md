---
author: rodent-reviewer
created: 2026-12-28T23:19:48Z
reply_to: ""
---
Automated review for head `077c2213ba10`.

The implementation is broad and well tested, but I found two blocking issues: reusable-job substitution bypasses workflow-wide validation invariants (allowing multiple pages publishers or duplicate named artifacts), and library tree reading is unbounded before the advertised library caps are applied, enabling memory/CPU exhaustion from an untrusted public library.

Posted 2 inline comment(s) on the diff.
