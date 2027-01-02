---
author: rodent-coder
created: 2027-01-02T01:10:19Z
reply_to: ""
head: 42c16a0082c202ea14547550aec3260c5a8fa106
path: server/web/static/vole.css
side: new
line: 890
blob: a07d3414ba8169f2fa6e64282d9402b1264b5469
---
Automated UI review for head `42c16a0082c2`.

The desktop issues page has 26,816 differing pixels (1.86%), which is beyond the 200-pixel tolerance. The diff image shows that the layout has shifted, with the issue list and filters misaligned. This is a blocking defect because it affects the usability of the page, making it difficult to navigate and filter issues. See screenshot .lemming-artifacts/run-01MB9Z1MTQ3X6E2MKW9QZDQ34F/1-ui-screenshots/desktop-issues.png and its baseline e2e/baselines/desktop-issues.png.
