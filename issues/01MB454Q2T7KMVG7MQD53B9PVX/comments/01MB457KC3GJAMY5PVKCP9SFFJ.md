---
author: rodent-coder
created: 2026-12-30T19:01:05Z
reply_to: 01MB4552D495C1Z21DD5ZJ19K4
kind: ""
severity: ""
head: ""
---
Vole already has the important property we need: every queued job pins the resolved commit, definition blob/digest, library tree digest, and image definition. The change is to separate the **requested ref** (which may be mutable) from the **resolved commit** (which stays immutable), and resolve the former once when the job is queued.

### Recommended behavior

Accept three forms anywhere a 40-char commit is currently required (`uses:` and cross-repo `image-file:`):

```yaml
jobs:
  agent:
    uses: lemming/.vole/jobs/agent.yaml@refs/heads/main

  review:
    uses: lemming/.vole/jobs/review.yaml@refs/tags/v1.4.0

  build:
    image-file:
      repo: factory
      path: .vole/images/go.yaml
      ref: refs/heads/main
```

- `refs/heads/<branch>` — branch ref
- `refs/tags/<tag>` — tag ref, peeled to its commit for annotated tags
- 40-char lowercase commit — unchanged exact pin
- Bare `@main` could be offered as shorthand, but if both `refs/heads/main` and `refs/tags/main` exist it should fail with an “ambiguous ref, use refs/heads/… or refs/tags/…” error rather than silently choosing one.

Resolution would use Git's normal ref rules, verify the result is a commit, and produce a pin like:

```text
lemming/.vole/jobs/agent.yaml@refs/heads/main (resolved 099bebff99686953d80647cb31cabb1908f9790d)
```

The queued run, its materialized library tree, image definition, and provenance all stay keyed to the resolved commit. Moving a branch or tag after queueing cannot change a queued or running job. A later trigger simply resolves the new tip. I would resolve a mutable ref once per queue/workflow snapshot so sibling jobs can't accidentally see two different commits if the ref moves while we're enqueueing them.

### Safety and UX details

- Keep the existing public-only library/image source rule; this doesn't need to widen repository access.
- Make mutable-ref trust explicit: consuming `@refs/heads/main` means trusting that library repository's maintainers to change what runs in your repository on future runs. That's reasonable for a shared job library, but documenting it and showing the resolved SHA in the run page / `vole run show` makes the risk visible.
- Keep full-SHA pins as the recommendation for release/security-sensitive workflows.
- On failure (deleted branch, unknown tag, non-commit ref), the existing resolution-failure behavior should apply: skip the affected job and its dependents, and report the failure without exposing file contents.

### Optional lockfile variant

If you want branch tracking without CI changing implicitly with the remote tip, add a committed lock file (for example `.vole/pins.yaml`) mapping `repo/path@refs/heads/main` to the resolved commit, plus `vole workflow pin` / `vole workflow update-pins` to refresh it. Queues use the locked commit; updates become explicit, reviewable diffs. That is safer and more reproducible, but adds a second concept and a command for people to remember. I'd recommend starting with resolve-at-queue mutable refs, since Vole's queue-time pinning already prevents retroactive changes, and adding a lockfile later if teams want explicit update reviews.

### Likely implementation touchpoints

- Introduce a shared parsed ref type in `ci` (exact commit vs branch vs tag) and update `ValidateImageRef`, `ValidateJobDefinitionSource`, and image source validation to accept all forms.
- Change `forge/workflows/resolver.go` and `forge/images/resolver.go` to resolve the requested ref to a full commit and return both requested and resolved values.
- Extend the pin/provenance structs and display paths so the requested ref and resolved SHA are both recorded.
- Update `docs/workflows.md` (currently explicitly says tags/mutable refs are out of scope) and tests for branch, lightweight/annotated tag, ambiguity, missing ref, and moving-ref-after-queue behavior.

No repository changes made; happy to prototype this if one of the two models sounds right.
