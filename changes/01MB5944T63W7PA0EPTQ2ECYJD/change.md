---
title: "Add first-class change request review submissions"
state: closed
author: keenan
base: main
head: ba295bcea402e48397814f7c041c9fd4635262bc
head_ref: feat/change-request-reviews
created: 2026-12-31T05:28:20Z
---
Reviews are currently inferred from individual finding comments, so one review with several findings emits several events and can trigger duplicate agent runs. Add a review record on the metadata branch (changes/<id>/reviews/<ulid>.md) and a vole change review command that writes it atomically with the summary, comments, replies, and thread resolutions. Emit one change_request_review.submitted event per submission and support on.change-request-review workflow triggers with state and author filters. The event payload carries the review id, state, head, summary comment, comment ids, and reply ids, so a consumer can run once per submitted review instead of once per finding.
