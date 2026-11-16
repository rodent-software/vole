---
author: keenan
created: 2026-11-16T19:14:24Z
reply_to: ""
---
The failed check was the existing job-budget test: it expected the timeout message to say exactly 300ms, but the step gets the budget remaining when it starts (293ms under CI load). I changed the assertion to accept any positive remainder up to the budget. New head: 502119f. ./vole workflow check and ./vole workflow run verify pass locally.
