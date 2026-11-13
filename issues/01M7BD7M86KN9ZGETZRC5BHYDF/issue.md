---
title: "Publish the docs site from main with a workflow"
state: closed
author: keenan
created: 2026-11-13T21:32:48Z
labels:
  - ci
assignees:
  - keenan
---
The documentation site has no CI path to publication. `mkdocs.yml` renders the
site into `dist/site`, and `docs/sites.md` describes `vole pages deploy`, but
nothing publishes it. It is currently unpublished:

```text
$ ./vole pages status
no site published on pages
```

## Scope

- Add `.vole/workflows/docs.yaml`, triggered on every push to `main`.
- Build the site from the pinned `requirements.txt` in the verify image, with
  `mkdocs build --strict`, matching the docs check in `verify.yaml`.
- Publish the output with the job's `pages: path: dist/site` field.

A contributor branch already builds the same site in `verify.yaml`; publishing
is deliberately main-only, so a branch that has not landed cannot change the
site.

## Acceptance criteria

- `vole workflow check` accepts the new workflow.
- `vole workflow run docs` builds `dist/site` locally.
- A push to `main` publishes the site, served at `<repo>.<pages_domain>` once the
  instance enables sites (`pages_domain` is empty by default and sites require a
  public repository).
