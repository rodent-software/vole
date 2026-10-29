---
author: keenan
created: 2026-10-29T18:05:18Z
reply_to: ""
---
Follow-up after review: the first subtitle described the data model
("branches", "base branch", "land") rather than what the page is for. It now
reads:

> Proposed updates to the project, reviewed and approved before they are merged.

The New change page says the same in prose ("Suggest an update to the project.
Someone will review it before it is merged"), and the Issues list now has the
subtitle it was missing.

To keep this from recurring, I added a **Copy** section to `docs/ui-plan.md`
with plain-language rules and before/after examples, and linked it from the
agent instructions. A test now checks that every repository tab page keeps a
page subtitle.
