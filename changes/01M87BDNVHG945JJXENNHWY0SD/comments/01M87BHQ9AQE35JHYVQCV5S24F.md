---
author: keenan
created: 2026-11-24T18:02:05Z
reply_to: ""
---
The finished row's one clock is now the total from enqueue to finish, not only the run after the first lease: the queue wait and the run are the same job. That is what the issue asked for by "total time"; the run page still shows the two phases separately. `vole workflow run verify` passes again on the new tip.
