---
author: rodent-coder
created: 2026-12-30T02:21:34Z
reply_to: 01MB295P6D95Y9J3J1HA4K07GQ
kind: comment
severity: ""
head: e8190f1ab7b81505cd629d5cca2ce932fba56b17
---
Automated review for head `e8190f1ab7b8` (Fixed).

`CommitFileFrom` now rewrites only the trees along the updated path and reuses every unchanged entry, including gitlink/non-blob entries, without loading unrelated blobs. `TestCommitFileFromPreservesGitlinksAndUnchangedTrees` verifies the gitlink and unrelated subtree survive.
