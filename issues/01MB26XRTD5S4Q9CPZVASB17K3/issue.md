---
title: "Plan and implement scoped cross-repository library pin updates"
state: closed
author: keenan
created: 2026-12-30T00:52:11Z
labels:
  - agent
  - software-factory
assignees:
  - rodent-coder
---
Every Lemming runtime/library change currently requires manual pin-bump change requests in Vole and Paca because a Vole run credential is scoped to one repository. Plan and implement the smallest safe slice for scoped cross-repository library dependency updates.

Scope:
- Design/implement explicit consumer relationships or dependency metadata so a library repository can identify repositories that pin its library/job definitions.
- Provide a narrowly scoped way for a trusted workflow/job/agent to propose updates in those consumer repositories — for example pin bumps in `.vole/workflows/agent.yaml` (and related pins) on contributor branches with change requests. Do not grant broad cross-repository write access: scope to declared repositories/paths, create contributor branches/CRs, respect each repository's ACL/path rules, require human approval and merge in every repo, and audit/rate-limit actions.
- Preserve the current restriction that ordinary jobs cannot reach unrelated repositories; make the delegation explicit and revocable.
- Add tests and documentation. If the full design is too large for one pass, deliver a concrete design plus the smallest working slice and open follow-up work rather than an unsafe shortcut.
