---
title: "Runners cannot publish pages with the documented role"
state: closed
author: keenan
created: 2026-11-13T22:35:33Z
labels:
  - ci
  - security
assignees:
  - keenan
---
`docs/deploy/runner.md` tells an operator to give a runner the `read` role:

```
vole admin ... acl set-role demo ci-runner-1 read
```

and explains it as "the read role lets it clone private repositories without
granting write access". Neither that guide, `docs/workflows.md`'s "Publish a
website", nor `docs/reference/workflow-reference.md#pages` mentions that a job
with a `pages:` block needs more.

`read` is not enough, and neither is `contribute`. The deploy runs on the runner
as `vole pages deploy`, which is a plain push of `refs/heads/pages`
(`docs/reference/workflow-reference.md:873-875`). The pre-receive hook then
applies two independent rules:

1. `server/hook/hook.go:150` — the actor needs `Contribute` or better.
2. `server/hook/hook.go:217-222` — a `Contribute` actor may only push
   `refs/heads/contrib/<actor>/` and the metadata branch, so `pages` still fails.

So only `maintain` (or an admin) can publish a site. `read` fails, `contribute`
fails, `maintain` works.

Observed on `rodent.software` in the `vole` repository, running the Docs
workflow at `a0172426`:

```
ci-runner-1 does not have maintain or contribute access to vole (role: read)
refs/heads/pages: the contribute role may only push branches under
  refs/heads/contrib/ci-runner-1/ and the issues branch (role: contribute)
site: published 49 file(s) to pages (29 changed)     # after set-role … maintain
```

This is not a one-off mistake by the operator: the shipped guide produces a
runner that cannot publish. And the workaround the error message points at is
much broader than the task — `maintain` gives a bot write access to every
unprotected branch of every repository it is authorized for, to publish one ref.

## Scope

- `docs/deploy/runner.md`: say what a repository whose workflow publishes pages
  needs, next to the existing `acl set-role` instructions.
- `docs/workflows.md` "Publish a website" and
  `docs/reference/workflow-reference.md#pages`: state the access requirement
  where a reader designs the job.
- Decide which of the two shapes is the intended one, and document that:
  - runners publish with `maintain`, and the guide says so plainly, including
    what that grants and how to keep it to the repositories that need it; or
  - the hook allows a runner named in the repository's runner allowlist to push
    the instance's pages ref, which would let the documented `read` stand for
    everything else. That needs a test beside the namespace rule in
    `server/hook/hook_test.go`.

## Acceptance criteria

- A reader who follows `docs/deploy/runner.md` and then adds `pages:` to a
  workflow either succeeds on the first run or is told, in the guide, exactly
  which role is required and why.
- The chosen rule is covered by a test: a runner pushing `pages` either is
  allowed with the documented role or is refused with a message that names the
  fix.
- No guide still claims `read` is sufficient for a repository that publishes
  pages.
