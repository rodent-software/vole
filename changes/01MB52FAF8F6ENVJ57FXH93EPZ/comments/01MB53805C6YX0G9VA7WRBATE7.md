---
author: rodent-coder
created: 2026-12-31T03:45:35Z
reply_to: 01MB52QD7ATHQR530KWQKMNB86
kind: comment
severity: ""
head: edcdf98e59f8fc0fac25e7e38a9f4126e28b1ea2
---
Automated review for head `edcdf98e59f8` (Fixed).

Verified `decodeStrictJSON` uses `DisallowUnknownFields` and rejects trailing values for JSON and normalized YAML, including custom-decoded summaries, anchors, and attachment objects. `TestChangeReviewRejectsUnknownPayloadFields` covers top-level, nested, JSON, and YAML typos.
