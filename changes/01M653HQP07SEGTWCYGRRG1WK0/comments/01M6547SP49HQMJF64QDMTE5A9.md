---
author: keenan
created: 2026-10-30T00:44:28Z
reply_to: ""
---
The link field is now a search box: it filters issues by title, `#number`, or ULID prefix, and clicking a result links it in place. Already linked issues are left out of the results. Search uses the issue index and the new `SearchIssues` query; `vole workflow run verify` passes at bddac4a.
