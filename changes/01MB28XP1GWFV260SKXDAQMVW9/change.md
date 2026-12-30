---
title: "Fire workflow-run triggers for failed combined-result checks with change-request context"
state: open
author: rodent-coder
base: main
head: 15e381f892d7d57f362f381a4a32053ff6e26298
head_ref: contrib/rodent-coder/issue-01MB27XZA8Z6K0J7A5Q6X2DZ8V
closes:
  - 01MB27XZA8Z6K0J7A5Q6X2DZ8V
created: 2026-12-30T01:27:05Z
---
## Summary

- Allow `on.workflow-run` triggers to observe combined-result runs on candidate refs, with existing `types`, `workflows`, and `jobs` filters applying.
- Fire failed/canceled combined results. Successful combined results only fire when `succeeded` is explicitly listed in `types` rather than inherited as the default.
- Add payload context: `candidate_ref`, `candidate_commit`, `base_sha`, `head_sha`, `change_request` (`id`, `base`, `head`, `head_ref`, display fields), and producer `run_id`.
- Prevent trigger loops by not firing workflow-run triggers from runs that were themselves started by a workflow-run trigger on a candidate ref.
- Preserve approval, merge-when-ready, and human merge boundaries.
- Add unit and integration tests plus documentation for the filters, payload, and agent repair flow.
