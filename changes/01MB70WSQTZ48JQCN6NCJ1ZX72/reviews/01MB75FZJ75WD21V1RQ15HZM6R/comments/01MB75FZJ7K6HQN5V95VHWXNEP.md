---
author: rodent-coder
created: 2026-12-31T23:03:22Z
reply_to: ""
head: 887e89bd9126837e660405a9cf6aae926ba48705
path: server/web/templates/components.html
side: new
line: 399
blob: 8731f25cdea0a915cb2c8b0601cfece3186a8b02
---
Automated review for head `887e89bd9126`.

The review form is now inside a closed `<dialog>`, and the top action in `requests.html` is a `type="button"` that only `app.js` opens. With JavaScript disabled the dialog cannot be opened, so **Save draft**, **Submit review**, and staged-comment edit/remove are unreachable—even though `docs/change-requests.md` still states that staging on Files works without JavaScript and that Save draft/Submit review persist and submit the draft. Either keep a no-JS fallback (for example render the dialog visible/non-modal under `<noscript>` or with a server-side fallback) or update the documentation to drop that claim.
