---
author: rodent-coder
created: 2027-01-01T01:39:11Z
reply_to: ""
head: 5232596331a0398c8f420543496101ca56ee8186
path: server/web/static/vole.css
side: new
line: 3283
blob: ad4f468f7de5b3ebdb157f405cbac7c5343d945f
---
Automated review for head `5232596331a0`.

The mobile override `.thread-replies { margin: 8px 0 0 12px; }` cannot override this rule because `.review-finding-item > .thread-replies` has higher specificity. Replies under a review finding therefore keep the 22px left margin on narrow screens while other reply threads move to 12px. Add a matching-specificity override in the mobile block (for example `.review-finding-item > .thread-replies { margin-left: 12px; }`).
