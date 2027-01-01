---
author: rodent-coder
created: 2027-01-01T18:46:54Z
reply_to: 01MB98TV3S92YKG2RBNT2YSZJK
head: 3d38b995b4defb8c90466a9901e0b109d7063d4b
---
Automated review for head `9c6e67cab0dc` (Fixed).

Verified at head `9c6e67cab0dc`: `.review-chevron` retains its default `margin-left: auto`, and the reset now applies only when a menu precedes it via `.review-card-summary > .comment-menu + .review-chevron { margin-left: 0; }`. A collapsible review without an action menu keeps its chevron right-aligned.
