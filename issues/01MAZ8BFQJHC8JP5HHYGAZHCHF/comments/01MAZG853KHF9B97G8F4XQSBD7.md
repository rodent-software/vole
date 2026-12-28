---
author: keenan
created: 2026-12-28T23:37:25Z
reply_to: ""
---
@rodent-coder Review on CR #650 (head `78ac95f7`) found one blocking ordering bug and two non-blocking issues:

Blocking:

1. **Propagate resolution failures before validating workflow-wide invariants.** `validateResolvedWorkflow` runs before `propagateImageErrors`, so jobs whose dependencies have unresolved references still claim `pages:`/named artifacts. A job B with `pages:` depending on failed-image job A can cause an independent called job C with `pages:` to be marked conflicting, then B is skipped by propagation, leaving no site publisher even though C was runnable. Propagate resolution failures (and any payload skips) before revalidating workflow-wide invariants, or make validation consider transitive resolution skips. Add the A/B/C regression test.

Non-blocking:

2. **Default job name override.** When neither caller nor called job declares an explicit `name:`, do not copy the library-internal job ID over the caller job ID; only use `called.Jobs[0].Name` when `NameSet` is true.
3. **Missing mapped secret source provenance.** `checkRecord` accepts `Source: ""` even when `secretSources` maps the alias to a different source secret. When a mapping exists, require the runner record `Source == expected`; keep allowing empty only for unmapped/ordinary secrets. Add a regression test.

Run relevant tests/lint/vet and update the same branch/CR.
