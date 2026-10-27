---
author: keenan
created: 2026-10-27T03:01:51Z
reply_to: ""
---
The branch/head discussion here produced two follow-up issues:

- #01M5XMWZ31K4607MHTXCD2VNZE — a contributor cannot move the head of their own
  open request: the only path is `vole change update --head`, which writes the
  metadata branch and needs maintain; the web and SSH have no equivalent.
- #01M5XMWZ310Z7W7N43T997HAQ6 — the head branch is discarded when a request is
  opened, so the page shows only `main ← 43f98bcd`. Recording it as advisory
  metadata would be a display change; `head:` stays the reviewed commit.

Neither changes this request.
