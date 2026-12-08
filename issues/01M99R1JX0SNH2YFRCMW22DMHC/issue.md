---
title: "Support the Paca artifacts branch on every repository"
state: closed
author: keenan
created: 2026-12-08T02:34:39Z
labels:
  - ci
---
Paca stores images in a Git branch named `paca` by default (`artifact/gitlfs/git.go`), with metadata in `index.json` and `manifests/sha256/`, and content-addressed LFS pointers under `objects/sha256/`. Vole is the supported host for that store, but Vole currently treats the branch as an ordinary source branch: it can appear in branch views, a push to it can queue workflows, and there is no image browser or branch-scoped ACL.

This issue makes the `paca` branch a first-class repository surface.

## Decision

- Every repository may have one `paca` branch. It is the Paca image store for that repository, not a source branch.
- A push to `refs/heads/paca` must not queue workflows, deploy pages, open a change request, or appear as an ordinary branch in the source branch picker. Vole should show it under an **Images** surface instead.
- Vole reads `index.json`, the manifests, and the LFS pointers to display the available images: image name/path, tags, digest, platform/architecture, size, and last update. A copyable `paca://` reference is part of the display.
- Repo readers can see the image list. Workflow runners can fetch `paca` metadata and LFS objects so `paca image pull` works. Only a scoped writer may push or update the branch.
- LFS transfer authorization follows the same ref ACL: a runner that cannot read `paca` cannot fetch its objects, and a reader or contributor cannot upload objects for it.

## ACLs

The current `runner` role can clone repositories and upload run artifacts and releases, but cannot push shared branches. A Paca image push is a push to `refs/heads/paca`, so it cannot simply use the existing runner role.

The design should be least-privilege:

- read `refs/heads/paca` and its LFS objects for workflow runners that pull base images;
- write only `refs/heads/paca` for a build job that publishes images, not `main`, tags, or any other branch;
- no write for readers, contributors, or arbitrary workflow jobs;
- decide whether this is a branch-scoped runner permission, a per-run credential, or an `acts-as`-style bot credential;
- define force-push, branch-delete, and history-rewrite rules. The store is content-addressed, but a rewrite can orphan LFS objects and break digest references.
- make the same decision for the base-images repository that hosts `macos-tahoe`, `alpine`, `debian`, and similar images (#453).

## Work

- [ ] Recognize `refs/heads/paca` as the Paca artifacts branch. Create it on repository creation or lazily on first image push; decide which, and make the empty state clear.
- [ ] Exclude `paca` pushes from workflow triggers, pages, required checks, and change-request base/head selection.
- [ ] Hide `paca` from the ordinary branch list; add an **Images** tab or page that reads the Paca index and manifests.
- [ ] Display image names, tags, digests, platform/architecture, size, and updated time; offer the exact `paca://` pull reference. Decide whether to show manifest details and layer/blob sizes.
- [ ] Add the corresponding API and, if useful, `vole image list`/`vole image show` commands. Keep the web view and CLI reading the same metadata.
- [ ] Add branch-scoped ACLs for `paca` read and write, including Git LFS upload/fetch over `git-lfs-transfer`. Reuse the existing role model where possible.
- [ ] Let a workflow runner pull `paca://` images with its normal SSH identity. Define how a job that runs `paca image push` or `paca build --push` receives its `paca`-only write credential.
- [ ] Protect `paca` from force-push, deletion, and ordinary branch pushes except by the scoped writer and instance admins.
- [ ] Decide quotas and retention for image blobs: per-repository size, unreferenced manifest/object garbage collection, tag deletion, and whether stale images are pruned by age.
- [ ] Add tests: a runner pushes an image and it appears in the Images view; a different runner pulls it; a reader/contributor cannot push it; a push to `paca` queues no workflow; a force-push or delete is refused; LFS fetch/upload is authorized by the same ACL.

## Open questions

- Is the branch name fixed as `paca`, or should Vole allow another name? Paca's default is `paca`; a fixed name keeps `paca://` resolution simple.
- Is the store per repository, per project, or a dedicated `paca/base-images` repository for the shared base set? The issue should support both, but the base set probably belongs in one repository.
- What is the writer identity for a workflow image push? A per-run credential scoped to `refs/heads/paca` seems safer than making the runner role a shared-branch writer.
- Does a normal clone fetch the `paca` branch and its LFS pointers? If not, how does a developer inspect or pull an image from a checkout?
- How do private repositories expose image metadata without leaking names or digests? The Images view follows repository visibility.
- Does Vole validate the Paca metadata layout and manifest digests, or display what the branch says? A malformed index should not break the repository page.
- How do image deletion and garbage collection interact with digests pinned in workflows and Pacafile locks?
- Does the Images view belong only on the repository page, or also on the instance-wide admin page for storage and quota reporting?

## Acceptance

- A workflow runner can pull a `paca://` image from a repository with its normal runner identity.
- A workflow job with the scoped write permission can push an image to `refs/heads/paca`; a reader or contributor cannot.
- The repository page lists the available images and their tags/digests, and a push to `paca` does not appear as source history or queue a workflow.
- LFS upload and fetch are allowed or refused by the same `paca` branch ACL.
- Force-push and delete are refused for everyone except the explicitly allowed writer and admins.
- The base-images repository used by #453 follows the same model.

Related: #453 (Paca-native base images), #454 (platform/architecture selection), #423 (VM backends), #452 (Paca executor), and Paca's Git + LFS store design (#71 there).
