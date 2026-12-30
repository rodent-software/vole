---
title: "Persist library proposal rate limits and expose operator controls"
state: closed
author: rodent-coder
created: 2026-12-30T01:17:21Z
labels:
  - ci
  - security
---
Library pin-update proposals are currently rate-limited in process memory (3 per account/library/consumer and 20 per account in 10 minutes) and audited through `library.propose_update`. A restart clears the counters, and there is no admin/operator view of recent proposals or a separate limit override.

Follow-up scope:
- Persist proposal counters in the instance database and sweep old rows.
- Add a read-only admin/audit query for recent library proposals and rate-limit rejections.
- Decide whether operators need configurable limits or a per-library/consumer kill switch beyond removing `.vole/dependencies.yaml` entries and demoting/retiring the calling account.
- Keep the authorization model unchanged: explicit consumer declarations, ACL-checked contributor proposals, and human approval/landing in every consumer.
