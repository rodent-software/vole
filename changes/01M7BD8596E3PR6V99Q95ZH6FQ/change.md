---
title: "Publish the docs site from main with a workflow"
state: merged
author: keenan
base: main
head: fbc5c5b9c89293eb2d090cc966f11896b957eb5a
head_ref: docs/publish-site
closes:
  - 01M7BD7M86KN9ZGETZRC5BHYDF
created: 2026-11-13T21:33:05Z
merged_base: 34a6094aa42dfc5760bf3b3d737887b7b093082e
merged_head: fbc5c5b9c89293eb2d090cc966f11896b957eb5a
merged_by: keenan
merged_at: 2026-11-13T21:41:43Z
---
Adds `.vole/workflows/docs.yaml`, which builds the MkDocs site and publishes it
as the repository's website on every push to `main`.

## Implementation

- Trigger is `on.push.branches: [main]` only. Every branch already runs the same
  docs build in `verify.yaml`, so the site changes only when work lands.
- The job uses `image-file: verify` and the pinned `requirements.txt`, then runs
  `mkdocs build --strict` with the output going to `dist/site` (from
  `mkdocs.yml`). A broken nav entry, template, or relative link fails the job
  instead of publishing a partial site.
- `network: bridge` is for the pip install; the deploy itself happens in the
  runner after the steps pass.
- `pages: path: dist/site` queues the deploy. Vole refuses a deploy from a run
  that is no longer the newest commit on the branch, so a queued older run
  cannot roll the site back.

## Verification

- `vole workflow check` reports `ok: 3 workflow(s)` and
  `vole workflow list` shows `docs.yaml` on `main` with one step.
- `vole workflow run docs` built the site in the verify image:
  `INFO - Building documentation to directory: /workspace/dist/site` and
  `ok: 1 job(s)`.

`vole pages status` currently reports no published site, so the first push to
`main` after landing creates it. Serving also requires the instance to set
`pages_domain` and the repository to be public; that is instance configuration,
not part of this change.

Closes #277
