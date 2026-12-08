---
title: "Recognize the Paca artifacts branch on every repository"
state: merged
author: keenan
base: main
head: 8978a5bf1f04578a80c87bd1ebb6f5f290d89260
head_ref: feat/paca-artifacts
closes:
  - 01M99R1JX0SNH2YFRCMW22DMHC
created: 2026-12-08T02:50:19Z
merged_base: a952c3aeae74939e824e091f9759911a241573ba
merged_head: 8978a5bf1f04578a80c87bd1ebb6f5f290d89260
merged_by: keenan
merged_at: 2026-12-08T16:40:59Z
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

- the **runner role** may publish to it with its own SSH key — no `acts-as`, no
  bot, and no change request. That role already uploads the blobs and runs the
  repository's code, so it is also the identity that may name them in an image;
- a **maintainer or admin** may push it, like any shared branch;
- a **contributor** and a **reader** may not, and LFS upload already excludes
  them, so the same role decides both halves;
- a **job credential** is a run of the same account and inherits the rule, but is
  not required;
- the runner role gains no other source-branch write: `main`, tags, and other
  accounts' contributor branches stay closed;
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
- **Writer identity** is the repository's runner role, using its own key. This
  deliberately departs from the issue's suggestion of a per-run credential: the
  runner already owns image bytes and the code that produces them, and requiring
  a bot per publish made the runner unable to maintain the images its workflows
  use. A per-run credential still works (it is the same account), but it is not a
  prerequisite.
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
docs explain that Paca, not source browsing, is the way to inspect it. A `paca`
push from *inside* a job still needs an `acts-as` credential and the LFS SSH
transport currently refuses a run credential, so job-side publication is a
separate change; the default path is the runner identity itself.

Closes #455. Related: #453, #454.
