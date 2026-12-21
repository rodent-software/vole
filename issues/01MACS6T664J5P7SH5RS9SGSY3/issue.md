---
title: "Rework the sign-in and sign-up layout"
state: closed
author: keenan
created: 2026-12-21T17:08:24Z
labels:
  - web
assignees:
  - keenan
---
The sign-in and registration pages have useful help text, but it runs together in one narrow card:

- Sign-in packs the passkey explanation above the field and the new-device instructions below the button into long paragraphs, with the primary action tucked under the input.
- Registration buries the role explanation inside the form, has no real step progress, and leaves the passkey step as dense paragraphs with no visual summary.
- Neither page uses the available width well, so the action and the help copy compete for attention.

Give both pages a split layout on wide screens: the form in a main card, with scannable help cards beside it. Use an icon/title header, full-width primary action, a clear account-switch footer, and move long explanations into short list items and a command block. Registration gets a two-step progress bar, moves the role capability into the help column, styles the branch preview, and gives step 2 a selected-name summary, prompt callout, privacy note, and balanced action row. Both layouts collapse to one column on narrower screens.
