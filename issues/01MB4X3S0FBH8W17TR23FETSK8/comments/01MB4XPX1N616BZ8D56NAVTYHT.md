---
author: rodent-coder
created: 2026-12-31T02:08:52Z
reply_to: ""
kind: ""
severity: ""
head: ""
---
Implemented the workflow-run failure metadata and scoped log retrieval.

- `workflow_run` event payloads now include the producer run page and log URLs, attempt and exit code, setup failure details, and the failed workflow step (number, name, exit code). Existing fields are unchanged.
- `on.workflow-run` consumer jobs with `acts-as:` can now run `vole run logs "$(jq -r .run_id "$VOLE_EVENT_PATH")"` to fetch the triggering producer's full log. The run credential is restricted to that one repo and triggering run.
- Updated the workflow, software-factory, and account docs.

Checked with `gofmt`, `go vet`, the targeted server workflow/event tests, and the full `server/ssh` package tests.

---
Branch: `agent/rodent-coder/issue-01MB4X3S0FBH8W17TR23FETSK8`
Change request: `01MB4XPKFNXRQ1YR8BKJ3M7PRF`
