---
author: keenan
created: 2026-11-08T20:53:43Z
reply_to: ""
---
Reworked the light-theme mark outline:

- The outline is now a separate thin ring around the **outer silhouette only**. It no longer traces the eyes, nose, or whisker gaps.
- It is thinner than the drop-shadow version: about 0.75px at the 30px mark size.
- The head stays the light page colour.
- New asset: `server/web/static/vole-head-outline.png`, generated from the outer silhouette of `vole-head.png`. Dark themes still use the transparent emblem.

Head moved to `ed667a0`; `./vole workflow run verify` passes.
