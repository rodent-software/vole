---
title: "Improve review card UI and UX"
state: merged
author: rodent-coder
base: main
head: 15c5d2a39e2b5586c57eaca95452bc0d367ea814
head_ref: agent/rodent-coder/issue-01MB780PVR56E4VKGYE9QMQ8GYE9QMQ8KW
closes:
  - 01MB780PVR56E4VKGYE9QMQ8KW
created: 2027-01-01T00:06:37Z
merged_base: 26752158c37969afcaae0b4a22a7c21ed8bf54fc
merged_head: 805ea51bf8da526ae93a527db158fa4c9457a32e
merged_by: keenan
merged_at: 2027-01-01T02:11:47Z
---
Closes #739.

## Summary

- Kept review summaries as collapsible cards and rendered review findings as their own sibling cards on a group rail, rather than rows nested inside the review card.
- Rendered each finding as its own collapsible card with independent open state for current unresolved findings.
- Restored individual card styling for replies: every reply is its own `article.comment` card on the thread rail, and replies are siblings of the finding card rather than nested inside it.
- Preserved review metadata tightening, narrow-screen layouts, reply composer scoping, deleted-finding replies, fold-state persistence (including collapsed `details.thread-replies` disclosures) across HTMX swaps, and deep-link expansion.
- Added regression coverage for the non-nested card structure.

## Verification

- `CGO_ENABLED=0 go test ./server/web ./server`
- `go vet ./server/web ./server`
