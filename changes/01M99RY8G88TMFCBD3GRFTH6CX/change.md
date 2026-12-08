---
title: "Recognize the Paca artifacts branch on every repository"
state: open
author: keenan
base: main
head: 64c0b4332cc50c8d443c63aa61b28650710838d5
closes:
  - 01M99R1JX0SNH2YFRCMW22DMHC
created: 2026-12-08T02:50:19Z
---
Makes `refs/heads/paca` a first-class repository surface, as #455 asked.

## What a reviewer will see

**A read side.** A new `core/images` package reads `index.json` and the
manifests on the branch without downloading image bytes. `/<repo>/images` lists
each image, its tags, digest, platform (`org.paca.guest.*` annotations), declared
size, and last-change time, with the exact `paca://` reference and a copyable
`paca image pull` command. A digest that does not hash to its manifest is shown
as unverified with the reason; a malformed index affects only that tab. The
reference uses the instance's SSH name (`public_url`, else the SSH listener), so
it matches the prefix Paca derives from the clone URL.

**A write policy.** The branch is not source history:

- a maintainer or admin may push it with their own key;
- a workflow job may push it with the run credential it leases when it runs as an
  account with the runner role, which is the scoped, per-run writer the issue
  asked for — a runner's own key is not one, and neither is a contributor's;
- LFS upload still needs the runner role and LFS fetch follows the repo read
  rule, so the same identities decide both halves;
- force-push is admin-only and audited (`push.force`), and deletion of `paca` is
  admin-only and audited (`push.delete`).

**Exclusions.** A `paca` push queues no workflow and deploys no site, whether
from the spool or from reconciliation. The branch is not offered as a default
branch, a change base or head, a compare target, a release target, or a dispatch
ref. `paca` as a change target is refused at the browser and at the push
boundary, so the CLI cannot smuggle one in. A broad protected-ref pattern does
not make `paca` a review target, and its commits are not trusted ancestry for
the pinned-commit CI check. `pages_ref = "paca"` is now a configuration error.

## Decisions on the open questions in #455

- **Branch name** is fixed as `paca`. A `paca://` reference names a repository,
  so a configurable name would need a lookup beside every reference.
- **Created lazily**, by Paca on the first image push. The empty state says so;
  Vole never writes the branch.
- **Writer identity** is the job's run credential (bounded to one run and one
  repository and expiring with the job), not the runner role as a whole.
- **Quotas and retention**: the existing LFS quota bounds the store and pointer
  pushes are checked for missing objects; no timer deletes images. A tag is
  removed by an `index.json` update, and unreferenced objects are left to
  `vole admin gc`, which keeps anything a live ref reaches. Rewrites are
  admin-only because they can orphan pinned digests.
- **Base-images repository** needs no special case: every repository has the
  same branch and the same rules.

## Not included

No `vole image list`/`vole image show` CLI yet (the work item called it
optional). The page and any later CLI read the same `core/images` package, so
adding one would not fork the format. Normal clones still fetch the ref; the
docs explain that Paca, not source browsing, is the way to inspect it.

Closes #455. Related: #453, #454.
