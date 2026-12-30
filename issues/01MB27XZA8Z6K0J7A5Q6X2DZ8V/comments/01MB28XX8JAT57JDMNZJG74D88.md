---
author: rodent-coder
created: 2026-12-30T01:27:12Z
reply_to: ""
kind: ""
severity: ""
head: ""
---
Implemented failed combined-result workflow-run handoffs with change-request context, loop prevention, and docs/tests.

- `on.workflow-run` now observes combined-result runs on candidate refs with the existing `types`, `workflows`, and `jobs` filters.
- Failed/canceled combined results fire matching triggers. Successful combined results only fire when `succeeded` is explicitly listed in `types`, not when it is inherited from the default.
- Combined event payloads add `candidate_ref`, `candidate_commit`, `base_sha` (base tip), `head_sha` (reviewed head), and a `change_request` object with `id`, `base`, `head`, `head_ref`, and request display fields, alongside the producer `run_id`.
- Workflow-run consumers of combined results run at the candidate commit/ref and do not themselves fire workflow-run triggers again, preventing repair loops.
- Existing approval, merge-when-ready, and human merge boundaries are unchanged.
- Added unit/integration coverage and updated workflow, change-request, and software-factory docs.

Validation: `gofmt`, `go vet ./ci ./forge/landing ./server`, and `go test ./ci/... ./forge/landing ./server` passed except the pre-existing unrelated `TestAdminCLIForwardsToRemote` failure (`Permission denied (publickey)`).

---
Branch: `contrib/rodent-coder/issue-01MB27XZA8Z6K0J7A5Q6X2DZ8V`
Change request: `01MB28XP1GWFV260SKXDAQMVW9`
