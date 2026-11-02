---
author: keenan
created: 2026-11-02T02:52:46Z
reply_to: ""
---
Four UI updates on top of the avatars:

- **Account menu**: the signed-in account's mark replaces the generic user icon
  in the top bar.
- **Issues table**: a real *Author* column and a new *Assignees* column, both
  showing portraits only. The `@name` assignee chips moved out of the title cell,
  so a row is now title + people.
- **Changes table**: the author is a portrait rather than a name.
- **Contributors**: already rendered through the shared avatar template, so it
  picked up the new marks with everything else — verified in the browser rather
  than assumed.

One accessibility detail: in a table cell the portrait is the only content, so
there is no printed name beside it. Those cells use a new `avatarOnly` helper that
keeps the profile link and an `aria-label` with the name, instead of the
`aria-hidden`/`tabindex="-1"` treatment a decorative avatar beside a printed name
gets. A test holds both cases.

Checked against a real instance in headless Chromium: top bar, issue list with two
assignees, a change request opened through the form, and the contributor list, at
2× in the dark theme. `vole workflow run verify` passes.
