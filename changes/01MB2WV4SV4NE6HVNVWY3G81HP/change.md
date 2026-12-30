---
title: "Add repository-level merge gate for resolved review findings"
state: open
author: rodent-coder
base: main
head: 460346a9efd7762712e9ff734ba009dfb5fa0d4f
head_ref: contrib/rodent-coder/findings-merge-gate
created: 2026-12-30T07:15:13Z
---
Add a repository-level merge gate that requires all top-level review findings to be resolved before landing, plus allow resolving findings on merged/closed requests for cleanup.

- ACL setting `require_resolved_findings` defaults to true (nil means enabled); `vole admin [--remote] acl require-findings enable|disable <repo>` and the Settings → Access checkbox toggle it. `acl show` text and JSON expose it.
- Landing (`vole change merge`, browser merge, merge-when-ready, and the pre-receive hook) refuses while open findings remain, naming the open finding IDs. Ordinary comments do not count as review debt. Disabling the setting restores the previous behavior.
- Resolving/reopening a finding is now allowed after a request is merged or closed, recorded against the frozen head, so stale findings left by older requests can be cleaned up. Web resolve controls remain available for cleanup.
- Add tests, docs, and regenerated CLI reference.
