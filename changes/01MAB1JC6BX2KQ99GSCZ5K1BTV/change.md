---
title: "Add use case guides for teams, open source, game dev, and software factories"
state: merged
author: keenan
base: main
head: 66a4f0e15442703124164617ddbf6f189fd039dd
head_ref: docs-use-case-guides
created: 2026-12-21T00:56:03Z
merged_base: caebb7108561e63a3c277600c0dc34fbdfc9bb9a
merged_head: 66a4f0e15442703124164617ddbf6f189fd039dd
merged_by: keenan
merged_at: 2026-12-21T00:59:12Z
---
Adds four task-oriented guides under docs/guides: private teams, open source projects, game development, and software factories. They are linked from the docs navigation, overview page, and llms.txt.

Also updates the supporting behavior and reference docs:
- contributors may upload LFS objects and use locks on their branches
- per-run acts-as credentials may use git-lfs-transfer for the job's repository
- Godot, Unity, and Unreal files are recognized for file icons, language summaries, and syntax highlighting
- the workflow image reference now documents the current flat Pacafile v1alpha2 format
- repository creation output and the quickstart use canonical role names
- the locks page and LFS docs explain administrator force-unlock

Verified with go test ./..., go vet ./..., gofmt, mkdocs build --strict, and scripts/check-links.py.
