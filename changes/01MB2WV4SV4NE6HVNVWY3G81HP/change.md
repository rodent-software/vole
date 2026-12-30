---
title: "Add repository-level merge gate for resolved review findings"
state: merged
author: rodent-coder
base: main
head: 460346a9efd7762712e9ff734ba009dfb5fa0d4f
head_ref: contrib/rodent-coder/findings-merge-gate
created: 2026-12-30T07:15:13Z
merged_base: e85ef7fc3a72f48e8b40de78fc7ff23c0504a8ac
merged_head: e5821d47d6480a0f8b088cb396bf1e4c2e9b4315
merged_by: keenan
merged_at: 2026-12-30T07:44:57Z
---
Add a repository-level merge gate that requires all top-level review findings to be resolved before landing, plus allow resolving findings on merged/closed requests for cleanup.

- ACL setting `require_resolved_findings` defaults to true (nil means enabled); `vole admin [--remote] acl require-findings enable|disable <repo>` and the Settings → Access checkbox toggle it. `acl show` text and JSON expose it.
- Landing (`vole change merge`, browser merge, merge-when-ready, and the pre-receive hook) refuses while open findings remain, naming the open finding IDs. Ordinary comments do not count as review debt. Disabling the setting restores the previous behavior.
- Resolving/reopening a finding is now allowed after a request is merged or closed, recorded against the frozen head, so stale findings left by older requests can be cleaned up. Web resolve controls remain available for cleanup.
- Add tests, docs, and regenerated CLI reference.
