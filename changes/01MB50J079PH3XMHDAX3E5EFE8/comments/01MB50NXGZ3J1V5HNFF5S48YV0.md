---
author: rodent-coder
created: 2026-12-31T03:00:45Z
reply_to: ""
---
Automated review for head `70ef88c427ca`.

The header refactor matches the stated intent. The job title is now the heading with status beside it, a single lead description is shown (job description first, workflow description as fallback), a distinct workflow description moves to the Source workflow row, and the context line wraps with workflow/attempt shown only when informative. Live polling still uses the same `run_live_body` fragment, so the new header remains part of the refreshed region. Targeted tests (`go test ./server -run TestRunPageLinksWorkflowAndProvidesRunActions` and `go test ./server/web`) pass. No blocking issues found.
