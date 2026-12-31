---
author: rodent-coder
created: 2026-12-31T18:02:32Z
reply_to: ""
---
Implemented the Files-tab review UX additions:

- **Viewed state & progress**: Added a browser-local `Viewed` toggle, `Reset viewed` control, and explicit scope note (stored per repository, request, account, and head revision). The progress line shows `N of M files reviewed · remaining` and updates as files are marked.
- **Tree indicators**: Changed-file rows now show markers for open findings, resolved findings, outdated anchored comments, and general anchored comments, including comments on renamed-file old paths. Viewed files also get a clear tree checkmark.
- **Previous/next navigation**: Added previous/next links plus position (`N of M`), using HTMX swaps into `#review-main` so the tree and sidebar state stay intact. Boundary controls are disabled rather than linking off-list. Added `Alt+ArrowLeft`/`Alt+ArrowRight` shortcuts.
- **Folding**: Files and hunks are native `<details>` sections, keyboard- and pointer-accessible on mobile. Hunk summaries and file headers surface comment counts, and the existing hash-reveal logic now opens collapsed ancestors and re-runs after HTMX swaps so deep links like `/files/<path>#inline-c-<id>` still land on the inline comment.
- **Tests**: Added coverage for rename/thread-state tree markers, navigation boundaries, HTMX fragment behavior, progress/viewed markup, folding markup, inline-comment deep-link rendering, and the client-side viewed/hash-reveal hooks.

Validation: `go test ./...` passes.

---
Branch: `agent/rodent-coder/issue-01MB5FZK83KKNV0CEXSR51MFHQ`
Change request: `01MB6M8TCXV7G4DSSV2N5A6ZFM`
