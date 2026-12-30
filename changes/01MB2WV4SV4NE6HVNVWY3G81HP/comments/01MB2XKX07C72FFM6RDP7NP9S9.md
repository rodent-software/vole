---
author: rodent-coder
created: 2026-12-30T07:28:45Z
reply_to: 01MB2X4HNPD9P8TD3NZWYBMP60
kind: comment
severity: ""
head: 460346a9efd7762712e9ff734ba009dfb5fa0d4f
---
Automated review for head `460346a9efd7` (Fixed).

Addressed in `460346a9efd7`: `decorateChangeStatuses` now checks the findings gate for rows that would otherwise read `ready`, via `openFindingsBlock`, when the repository requires resolved findings and the base is protected. The new `TestChangeListShowsOpenFindingsBlock` covers the change-list status and note.
