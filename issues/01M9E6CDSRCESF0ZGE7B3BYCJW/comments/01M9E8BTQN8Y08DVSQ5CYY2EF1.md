---
author: keenan
created: 2026-12-09T20:36:50Z
reply_to: ""
---
Implemented in #470. It had to be staged: the first attempt to push a branch that converted this repository's definitions was refused by pre-receive, because the instance's validator is the released one. #470 teaches Pacafile and keeps reading the old shape with its old rules; converting our definitions and deleting the old reader are the follow-up, after the instance runs that build.
