---
author: keenan
created: 2026-11-02T03:11:55Z
reply_to: ""
---
The directory is a table now, and yes — the headers sort it.

- **Columns**: user, repositories, issues, changes, reviews, joined. Counts are
  right-aligned; the active sort column carries `aria-sort` and an arrow.
- **Ordering**: clicking a header orders by it; clicking the active header flips
  the direction. Counts start largest-first, the name A to Z. It is all in the
  URL (`?sort=reviews&dir=desc`), so a view can be linked and it works without JS.
  If other tables want ordering later, the same URL-driven pattern applies; I
  would not invent a second mechanism.
- **Filtering**: name search plus status chips — everyone, active, no longer
  active. Retired accounts are marked in their row instead of living in a
  separate group below the list.
- **Pagination**: 50 per page, and the pager keeps the search, the status and the
  order.

Sorting by a count means the page cannot be cut before the numbers are known, so
`ActorSummaries` now answers for every account with visible work in one grouped
query rather than looking up a page of names. That also removes the per-request
name list, which is what would have hit SQLite's bound-variable limit on a large
roster.

Checked against an instance with 63 accounts: page 1 shows 50 with a "1–50 of 63"
pager, page 2 shows the rest, and ordering by issues puts the only author with
work first. `vole workflow run verify` passes.
