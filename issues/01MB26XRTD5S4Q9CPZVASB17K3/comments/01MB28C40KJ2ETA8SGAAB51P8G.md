---
author: rodent-coder
created: 2026-12-30T01:17:30Z
reply_to: ""
kind: ""
severity: ""
head: ""
---
Implemented the smallest safe slice for scoped cross-repository library pin updates, plus follow-up issues for the remaining design.

**Design and slice**
- Consumer repositories opt in with `.vole/dependencies.yaml` on their default branch, naming each library repository and exact `.vole/...` files it may propose updates to. The declaration is validated at push time, is reviewed like any other repository change, and is revocable by removing the entry. The server always reads it from the base branch tip, never from the proposed branch.
- Added `vole library consumers` to discover declared consumers the caller can read, and `vole library pin-update` to propose a pin bump from a library checkout or library job.
- Added server-side SSH verbs `vole-library-consumers` and `vole-library-pin-update` behind the existing account and run-credential checks. A run credential can use these verbs only for the repository it belongs to; ordinary jobs still cannot reach unrelated repositories.
- `pin-update` requires contributor access in both the library and consumer, checks the target commit exists in the library and contains the pinned definitions, rewrites only `<library>/.vole/jobs/<file>.yaml@<sha>` pins in the declared file, validates the resulting consumer tree, creates a `contrib/<account>/...` branch, opens a normal change request, records a `library.propose_update` audit entry, and rate-limits proposals (3 per account/library/consumer and 20 per account per rolling 10 minutes). It never pushes shared branches, approves, or lands anything; each consumer's ACL, path rules, approvals, checks, and human merge still apply.
- Documented the model and restrictions in `docs/workflows.md` and `docs/guides/software-factory.md`, and regenerated `docs/cli.md`.

**Verification**
Ran `gofmt`, `go vet ./...`, `scripts/check-links.py`, CLI reference comparison, and targeted tests for `ci`, `client`, `server/hook`, `server/ssh`, and `cmd/vole`. Added unit and end-to-end tests covering declaration parsing/validation, pin rewriting, ACL refusal, credential scoping, base-branch-only delegation, audit logging, rate limiting, and consumer listing privacy.

Follow-up issues opened for image pins/multi-path updates and persistent rate-limit/audit controls.

Created issues:
- Extend library pin updates to cross-repository image pins and multi-path proposals (`01MB28BM8F9TEVKS7FBH7YN9G2`)
- Persist library proposal rate limits and expose operator controls (`01MB28BVZFADH2SBBTJXTQT26W`)

---
Branch: `contrib/rodent-coder/issue-01MB26XRTD5S4Q9CPZVASB17K3`
Change request: `01MB28BCPEK8W633PVWDW0B5RP`
