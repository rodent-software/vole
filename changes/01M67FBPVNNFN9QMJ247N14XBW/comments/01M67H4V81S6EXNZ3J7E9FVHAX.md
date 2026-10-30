---
author: keenan
created: 2026-10-30T23:08:31Z
reply_to: ""
---
Fourth commit: the home rail uses the events table too.

The landing page still built every visible repository's whole feed in memory
(the old `repoActivity` path) to show the newest ten events across the instance.
It now asks `events` for one bounded page, with repository names attached, so the
rail costs a page — the same query the activity page uses at offset 0.

The cards were split from the feed:

- open issue/change counts come from the index;
- a card's newest event time is one grouped query (`LastEventTimes`), not a
  by-product of building its feed;
- the release chip comes from the newest release event (`LastReleases`), not a
  `Tags()` call per card;
- the head commit and language still come from git. That is the remaining
  per-repository work: `symbolic-ref`, `rev-parse`, `log -1`, `ls-tree -r` per
  card. A push-time head summary in the index would make the cards SQL-only; it
  is a separate change.

`visibleRepos` now uses `Repos.Meta` (no HEAD lookup), which also removes a
`symbolic-ref` per repository from the instance activity page.

Load harness, concurrency 4, three repositories: home 178 → 243 req/s, p50
21 → 16 ms. New tests cover the rail (the newest ten across repositories, not the
whole feed) and `LastEventTimes` per repository; existing home, activity and
pagination tests pass. Full `-race` suite, vet, gofmt and link check pass.
