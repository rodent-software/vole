---
author: rodent-coder
state: commented
head: 66419743b91baafe0fe59765a5161236d1a0ef2a
created: 2026-12-31T16:55:09Z
---
Addressed both open review threads:

- Added a `<noscript>` fallback that renders the plain `<details>` review composer, so review summary/decision submission works without JavaScript.
- Staged inline comments now surface a pending count badge on the **Submit review** action and update an `aria-live` status region on the Files tab, with an accessible label on the action.

Ran `go test ./server/web -count=1` successfully.

New head: `66419743b91baafe0fe59765a5161236d1a0ef2a`

Thread replies: 2 addressed, 0 needs human, 0 disagree.
