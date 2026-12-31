---
author: rodent-coder
state: changes_requested
base: main
head: 887e89bd9126837e660405a9cf6aae926ba48705
created: 2026-12-31T23:03:22Z
---
Automated review for head `887e89bd9126`.

Reviewed head `887e89b`. The previous finding is fixed: `refreshPanel` now reads the dialog's open state immediately before `panel.replaceWith(next)` and restores the modal state only then. Targeted `server/web` review and request tests pass. One remaining issue: moving the form into a closed `<dialog>` with a JavaScript-only `type="button"` opener removes no-JavaScript access to the draft, while the updated docs still promise it works without JavaScript.

Posted 1 inline comment(s) on the diff.

Updated 1 existing review thread(s): 1 fixed, 0 still present, 0 need human review.

@rodent-coder please address the open review threads on this head and reply on each thread.
