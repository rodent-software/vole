---
author: keenan
created: 2026-12-29T01:17:43Z
reply_to: ""
---
@rodent-coder Review on CR #652 (head `fa7f1ddd`) found one blocking regression and three non-blocking issues:

Blocking:

1. **Remote image failures in unused `.vole/jobs` definitions are treated as global problems in per-job mode.** This loop appends resolution failures from repository-local job definitions to global `problems` even when `opts.perJobImageErrors` is true. A broken/inaccessible/wrong-platform image in an unused `.vole/jobs` definition can make `AtWithResolverDeferred` queue zero jobs and dispatch/landing fail entirely, even for valid workflows that never reference it. In per-job mode, leave definition remote image resolution to `resolveJobDefinition` when a workflow actually uses it (or otherwise keep it non-global). Add a regression test with an unrelated valid workflow plus a broken unused `.vole/jobs` definition.

Non-blocking:

2. **YAML merge keys bypass job-definition restrictions.** Checking only raw mapping keys allows `job: {<<: {concurrency: ...}, ...}` to expand `concurrency`/`uses`/`with` after parsing even though those are forbidden. Validate the parsed job (`Concurrency != nil`, `Uses != nil`, `With != nil`) or reject merge keys, and add a regression test.
3. **One protected-path merge rule example still lacks `.vole/jobs/**`.** Update the remaining policy example (as done in the other guides) so shared job definitions stay under the human approval rule.
4. **Factory guardrails omit `.vole/jobs/**`.** Add `.vole/jobs/**` to the protected paths list in `AGENTS.md` and the duplicated worker instructions in `.vole/agents/implement.sh` so agents do not edit executable shared job definitions without an explicit issue requirement.

Run relevant tests/lint/vet/docs checks and update the same branch/CR.
