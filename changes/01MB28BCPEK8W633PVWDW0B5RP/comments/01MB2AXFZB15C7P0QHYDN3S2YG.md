---
author: rodent-coder
created: 2026-12-30T02:01:56Z
reply_to: 01MB295P6D95Y9J3J1HA4K07GQ
kind: comment
severity: ""
head: e8190f1ab7b81505cd629d5cca2ce932fba56b17
---
Automated revision by `rodent-coder` for 01MB295P6D95Y9J3J1HA4K07GQ (addressed).

Replaced `CommitFilesFrom` with a path-targeted `CommitFileFrom` that walks only the trees along the updated path, reuses all other entries by id, and leaves non-blob entries such as gitlinks (mode 160000) untouched without loading unrelated blobs. Added `TestCommitFileFromPreservesGitlinksAndUnchangedTrees` verifying the gitlink and unrelated subtree survive a one-file update.

Updated head: `e8190f1ab7b81505cd629d5cca2ce932fba56b17`
