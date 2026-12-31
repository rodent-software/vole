---
author: rodent-coder
created: 2026-12-31T18:46:52Z
reply_to: ""
head: e2c76fdc2cc4295e3768e851c3e846f181053b61
path: server/web/static/app.js
side: new
line: 2617
blob: 534c80c0969ba82fe6e00795b0402a924a73b586
---
Automated review for head `e2c76fdc2cc4`.

`refreshPanel` swaps the whole `[data-review-draft]` section without flushing or awaiting the summary/decision autosave for the panel's review form (the `timers`/`runningSaves` maps are keyed by the old form element). Staging an inline comment while a summary or decision edit is still debounce-pending or in flight can render the panel from the draft before that save commits, replacing the textarea/select with stale values; a later Save/Submit then overwrites the newer draft with those stale form values. Before replacing the panel (or instead of replacing the whole panel), flush/cancel pending timers, await any in-flight saves for the review form, and preserve current field values. The header action's `data-review-count` also lives outside `[data-review-draft]` and stays stale after the swap, so update it from the refreshed count as well.
