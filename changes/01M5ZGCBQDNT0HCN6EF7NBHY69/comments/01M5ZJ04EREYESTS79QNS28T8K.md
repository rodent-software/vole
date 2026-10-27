---
author: keenan
created: 2026-10-27T20:49:30Z
reply_to: ""
---
Header follow-up in b0fd812: the mark is the header link's only content, at 28px
(up from 22px), so the tile is no longer read as a chip beside a wordmark. The
link keeps `aria-label="Vole home"`, so removing the visible text does not remove
the accessible name.

Checked at 28px on `--bg-panel` and on the light page: the face carries the mark
in both. `verify` still passes.
