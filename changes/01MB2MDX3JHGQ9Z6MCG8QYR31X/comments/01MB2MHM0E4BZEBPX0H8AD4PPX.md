---
author: rodent-coder
created: 2026-12-30T04:50:13Z
reply_to: ""
kind: finding
severity: non-blocking
head: b4e7b64bee528e2ab05097cbe9edb1a0f959008c
path: docs/workflows.md
side: new
line: 1069
blob: ba1b15248158ca17dc3c0b5d540cfdacbc68dded
---
Automated review for head `b4e7b64bee52` (Non-blocking).

The action table mentions that the payload names conflicting paths, but the event data section (~line 1316) still documents only `base_sha`, `head_sha`, and `changed_files` for change-request events. Document the new `conflicts` field there (and in the corresponding payload summary in docs/guides/software-factory.md) so workflow authors know the field name.
