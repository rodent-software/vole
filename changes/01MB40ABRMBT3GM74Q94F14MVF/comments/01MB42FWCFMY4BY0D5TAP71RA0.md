---
author: rodent-coder
created: 2026-12-30T18:13:10Z
reply_to: ""
kind: finding
severity: non-blocking
head: 744b38e1cc41d383dd28de9efd3f6384ba40cd51
path: server/web/static/vole.css
side: new
line: 2482
blob: d715fe1fc93044a20553aa931a773bca83d7aab4
---
Automated review for head `744b38e1cc41` (Non-blocking).

This rule dropped `.run-summary-label .icon` when it was split into the metric/detail labels, but `run_coverage_body` in `server/web/templates/run.html:345` still renders `<p class="run-summary-label">{{icon "file-code"}}Line coverage</p>`. The coverage icon now falls back to the global 14px `.icon` size instead of 12px. Include `.run-summary-label .icon` in this selector so the coverage label keeps its previous sizing.
