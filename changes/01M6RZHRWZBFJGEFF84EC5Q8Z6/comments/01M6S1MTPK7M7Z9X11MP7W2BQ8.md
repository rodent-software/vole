---
author: keenan
created: 2026-11-06T18:23:58Z
reply_to: ""
---
Correction: the deletion commit I pushed an hour ago did not contain the deletions, and the UI was right.

What happened: after `git rm -r deploy/terraform` I ran `git reset` to unstage a batch of edits and then re-added the paths I wanted, and `deploy/terraform` was not in that list. The trees stayed in the branch tip, so the change request correctly showed them as added against `main`. The working tree had them deleted, which is why my own `find` and `check-deploy` run looked clean — they read the working tree, not the pushed commit. The docs rewrite was left uncommitted for the same reason.

Fixed by amending the deletion commit and adding the docs as its own commit, then force-pushing the branch (`--force-with-lease`). Head is now `942c93c`, merge clean, no approvals were affected.

Net diff against `main` is now:

```
.dockerignore                                   A
.gitignore                                      M
.vole/images/verify.yaml                        M
.vole/workflows/verify.yaml                     M
README.md                                       M
deploy/README.md                                A
deploy/cloud-init/render.sh                     A
deploy/cloud-init/runner.yaml                   A
deploy/cloud-init/vole.yaml                     A
deploy/docker/*                                 A
docs/README.md                                  M
docs/deploy/*                                   A
docs/packaging.md                               M
docs/runner.md                                  M
packaging/nfpm.yaml                             M
packaging/runner.env                            A
packaging/systemd/vole-runner.service           A
scripts/check-deploy.py                         A
```

No Terraform files, in either direction.

The check I should have run before pushing, and have run now: `git diff --name-only origin/main HEAD` on the committed tree rather than trusting a check that reads the working tree.
