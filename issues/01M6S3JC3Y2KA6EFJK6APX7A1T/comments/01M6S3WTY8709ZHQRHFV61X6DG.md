---
author: keenan
created: 2026-11-06T19:03:17Z
reply_to: ""
---
Implemented on `changes-tree` as #203 (01M6S3V62Y5XZJ48SB32SRFM0S). The directory and the record-file rename are together because both change the tree format.

Still to do after #203 lands and the instance runs the new build: rewrite the live `vole` branch. That is an admin force-push, which this repository's contributing rules forbid an agent to perform, so it is left for the operator. The change request records the dry-run result and the write-freeze/ordering constraint.
