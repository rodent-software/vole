---
title: "Clean up visual inconsistencies found in the live review"
state: closed
author: keenan
created: 2026-12-19T22:24:55Z
---
A desktop and mobile visual review of the live forge found these issues to fix together:

1. Mobile repo and change-section tab strips hide the active tab off-screen.
2. Login, register, and enrollment buttons sit outside their form card.
3. The search palette shows both the native search cancel control and its own close button; shorten the placeholder and align its accessible label with what it searches.
4. Mobile tables rely on hidden horizontal scrolling; make Users, Issues, Changes, Runs, Releases, and release file tables readable without clipping actions.
5. Run log step rows have no expand affordance.
6. Replace leftover parenthetical plurals such as commit(s), line(s), file(s), approval(s), report(s), result(s), item(s), tag(s).
7. Standardise Source vs Code section naming.
8. Reconcile the three status typographies (state plates, run statuses, list row statuses).
9. Settle section heading icons and Comments vs Discussion wording.
10. Keep the mobile topbar SEARCH cell's all-caps label instead of collapsing it to an icon only.
11. Let the mobile clone popover show the full SSH command.
