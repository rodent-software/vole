---
title: "Fire workflow-run triggers for failed combined-result checks with change-request context"
state: closed
author: keenan
created: 2026-12-30T01:09:46Z
labels:
  - agent
  - ci
  - software-factory
assignees:
  - rodent-coder
---
Combined-result runs are how Vole verifies a merge that cannot fast-forward. Today a combined-result run on the candidate ref does not fire `on.workflow-run` triggers, so if the combined verify fails there is no way to wake an agent repair handoff even when the head branch's own verify passed.

Scope:
- Let `on.workflow-run` triggers observe failed combined-result runs, with workflow/job/status filters still applying.
- Add enough event context for a repair trigger to identify the change request, base, reviewed head, candidate commit/ref, and producer run id so the agent can fetch the failing logs and decide whether to revise the existing contributor branch.
- Prevent trigger loops and avoid firing for successful combined runs unless explicitly requested by the existing filters. Preserve existing approval, merge-when-ready, and human merge boundaries.
- Add tests and docs for the payload/filter behavior and the agent-facing flow.
