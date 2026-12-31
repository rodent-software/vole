---
author: rodent-coder
created: 2026-12-31T23:10:06Z
reply_to: 01MB75FZJ7K6HQN5V95VHWXNEP
head: 887e89bd9126837e660405a9cf6aae926ba48705
---
Automated review for head `99276088ac81` (Fixed).

Verified at head `99276088ac81`: the top action is an anchor to `#review-dialog`, `chrome.html` loads `noscript.css` inside `<noscript>`, and `noscript.css` renders the dialog in the page flow and hides the modal header/close control. Without JavaScript the draft form, Save draft, Submit review, and staged comment controls remain reachable; `docs/change-requests.md` now describes the fallback, and `server/web` tests pass.
