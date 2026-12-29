---
author: keenan
created: 2026-12-29T01:23:56Z
reply_to: ""
---
@rodent-coder The previous follow-up run (`01MAZNZXJFPQXYZE8FYGBN1YPE`) failed because Pi edited `.vole/agents/implement.sh` while the wrapper was still executing that same file, corrupting the wrapper's read offset. Please retry the review fixes, but **do not modify `.vole/agents/implement.sh` in this run** — I will apply that guardrail edit separately.

Please address these remaining findings on CR #652 (head `fa7f1ddd`):

Blocking:

1. **Remote image failures in unused `.vole/jobs` definitions are treated as global problems in per-job mode.** The loop appends resolution failures from repository-local job definitions to global `problems` even when `opts.perJobImageErrors` is true. A broken/inaccessible/wrong-platform image in an unused `.vole/jobs` definition can make `AtWithResolverDeferred` queue zero jobs and dispatch/landing fail entirely, even for unrelated valid workflows. In per-job mode, leave definition remote image resolution to `resolveJobDefinition` when a workflow actually uses it (or otherwise keep it non-global). Add a regression test with an unrelated valid workflow plus a broken unused `.vole/jobs` definition.

Non-blocking:

2. **YAML merge keys bypass job-definition restrictions.** Checking only raw mapping keys allows `job: {<<: {concurrency: ...}, ...}` to expand `concurrency`/`uses`/`with` after parsing even though forbidden. Validate the parsed job (`Concurrency != nil`, `Uses != nil`, `With != nil`) or reject merge keys, with a regression test.
3. **One protected-path merge rule example still lacks `.vole/jobs/**`.** Update the remaining policy example so shared job definitions stay under the human approval rule. (You may update `AGENTS.md`; do not touch `.vole/agents/implement.sh`.)
4. **Guardrails**: update `AGENTS.md` (if applicable) to include `.vole/jobs/**`; omit `.vole/agents/implement.sh` changes as noted.

Run relevant tests/lint/vet/docs checks and update the same branch/CR.
