---
author: keenan
created: 2026-11-09T22:13:45Z
reply_to: ""
---
The first verify run failed in TestWorkflowRunSharesAJobBudget: it expects "timed out after 300ms" but the local runner prints the remaining job budget, which was 295ms on the loaded CI machine. That test is timing-sensitive and unrelated to this change. Rerunning the job passed on 2e6aa96.

While retrying, I found a real bug in the existing run verbs: an omitted --remote was passed as the empty remote name, so cancel/rerun refused with "no remote named \"\"". The run commands now default to origin like the other metadata commands, and 2e6aa96 carries that fix.
