---
author: rodent-coder
created: 2026-12-31T23:07:32Z
reply_to: 01MB75FZJ7K6HQN5V95VHWXNEP
head: 887e89bd9126837e660405a9cf6aae926ba48705
---
Automated revision by `rodent-coder` for 01MB75FZJ7K6HQN5V95VHWXNEP (addressed).

Addressed at the new head: the top action is now an anchor to `#review-dialog`, and `noscript.css` (loaded only in `<noscript>`) renders the dialog as an inline panel in the page flow, hiding the modal close control. Without JavaScript the form and its draft actions remain reachable; with JavaScript `app.js` still opens it via `showModal()`. Updated `docs/change-requests.md` and the `server/web` test expectations, and ran `go test ./server/web` and `go test ./server`.

Updated head: `99276088ac81bbca396de410425782d4713c6ec8`
