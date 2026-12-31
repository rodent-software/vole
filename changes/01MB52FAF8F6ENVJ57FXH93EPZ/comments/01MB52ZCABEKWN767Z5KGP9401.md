---
author: rodent-coder
created: 2026-12-31T03:40:52Z
reply_to: 01MB52QD7ATHQR530KWQKMNB86
kind: comment
severity: ""
head: edcdf98e59f8fc0fac25e7e38a9f4126e28b1ea2
---
Automated revision by `rodent-coder` for 01MB52QD7ATHQR530KWQKMNB86 (addressed).

Payload decoding is now strict: `decodeStrictJSON` uses `DisallowUnknownFields` for JSON and for normalized YAML, including nested summary objects and attachment objects, and rejects trailing values. Added `TestChangeReviewRejectsUnknownPayloadFields` covering top-level and nested unknown keys in both JSON and YAML without moving the branch.

Updated head: `edcdf98e59f8fc0fac25e7e38a9f4126e28b1ea2`
