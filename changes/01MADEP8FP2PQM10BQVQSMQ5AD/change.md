---
title: "Map forge importers in a design spike"
state: open
author: keenan
base: main
head: 70d7fb9bf1d3009c07bf18da391f4ec2a3175992
head_ref: import-spike
closes:
  - 01MADEMHC4CN210Y0R71R503QW
created: 2026-12-21T23:23:50Z
---
Adds IMPORTING.md, a spike mapping GitHub, GitLab, Forgejo/Gitea, and Bitbucket Cloud onto Vole's Git, LFS, issue, change-request, review, and release models.

Findings:
- Git refs/commits and LFS migrate directly; repo names, labels, titles, and account names need transforms.
- Identity, numbering/cross-reference rewriting, event history, reviews/approvals, and squash/rebase-merged PRs are the hard mismatches.
- Upstream approvals must never become Vole approvals; open requests need fresh Vole review.
- CI workflows/runs, ACLs, secrets, wikis, milestones, packages, and project boards are out of scope.
- Recommended order: GitHub, GitLab, Forgejo/Gitea, then Bitbucket Cloud; SourceHut deferred.

Decisions needed before coding: authorship/identity mapping policy, provenance/journal storage, bulk metadata write path, treatment of historical squash/rebase PRs, and how to set the default branch during import.
