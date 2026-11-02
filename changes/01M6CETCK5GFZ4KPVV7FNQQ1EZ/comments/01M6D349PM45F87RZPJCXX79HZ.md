---
author: keenan
created: 2026-11-02T02:59:00Z
reply_to: ""
---
Review feedback: the marks were harder to read than names, so **the avatars are
gone**.

- The account menu is back to the user icon.
- The issue table keeps its author and assignee columns, but with names: the
  author is a name link, and the assignee cells are the `@name` chips that link to
  the filtered list.
- The change table, the profile header, the directory and the contributor list
  all show names only.

Everything that existed to draw a mark is deleted, not just hidden: the DiceBear
bundle and its licence file, the entry source that built it, the Landscape style,
`avatar.go` and its tests, the avatar template and helpers, the avatar palette in
`everforest.css`, the illustration rules in `vole.css`, and the `app.js` block
that rendered and re-rendered marks on a theme change. `NOTICE` is one entry
smaller and the licence check confirms the inventory matches what ships.

What stays from this change request is the profile directory, the profile pages,
the safe markdown mention links, and the issue/change table layout. `vole workflow
run verify` passes.
