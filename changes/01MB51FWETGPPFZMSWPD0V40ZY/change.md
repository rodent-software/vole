---
title: "Consolidate change request status in the details panel"
state: merged
author: rodent-coder
base: main
head: 9522a1aa054d36b67aef132d7bc97011585d716a
head_ref: agent/rodent-coder/issue-01MB514Z9B0231MDQWCCQEPCRQ
closes:
  - 01MB514Z9B0231MDQWCCQEPCRQ
created: 2026-12-31T03:14:56Z
merged_base: 70ef88c427ca1723e3be764282b8f2d63d9e8bef
merged_head: 75dcf5cf55532ae931b706cf9210a13831f6d729
merged_by: keenan
merged_at: 2026-12-31T03:34:00Z
---
Adds a consolidated status entry at the top of the change request details panel using the same status vocabulary as the change list, including merge conflicts. Merge conflicts now show a condensed message instead of listing every conflicting file. The status updates with live polls and write responses.
