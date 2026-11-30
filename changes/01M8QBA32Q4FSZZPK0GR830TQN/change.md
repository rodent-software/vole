---
title: "Let repo create choose visibility, not an owner"
state: merged
author: keenan
base: main
head: d74e7e231de16fa00366dc8ccc392fc9c637b52d
head_ref: repo-create-visibility
closes:
  - 01M82CC7G9W46PRP89GQ5CNMDE
created: 2026-11-30T23:05:46Z
merged_base: 3455902aa415e013b0e5525e3fd2271a2b1a4e9a
merged_head: d74e7e231de16fa00366dc8ccc392fc9c637b52d
merged_by: keenan
merged_at: 2026-11-30T23:07:29Z
---
Replace `--owner` with `--visibility private|public` on `vole admin repo create`, the SSH admin command, and the web New repository form.

Owner was only ever the first ACL entry: the repository stores no owner, and an instance admin already administers every repository. Visibility is the one access fact the create path needs, so it is written into the initial rule set inside `forge/repo.Create` rather than by a second call. A private repository starts with no account entries; `acl set-role` grants access afterwards, which is also what the quickstart and deploy docs now show.

Verification: `vole workflow run verify` passed all jobs, including the race suite. `docs/cli.md` was regenerated with `vole help --markdown`.
