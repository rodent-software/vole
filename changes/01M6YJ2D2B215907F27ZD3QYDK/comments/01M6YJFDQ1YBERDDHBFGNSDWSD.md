---
author: keenan
created: 2026-11-08T21:54:18Z
reply_to: ""
---
Follow-up on the same branch: the rule now belongs to a wrapper in every tab row.

- `.tabrow` carries the rule; Admin, Settings, and the change sections wrap the same `.tabs` strip in it. The repository header already put its rule on `.repohead`, so all four now start and end on the content edges.
- The change sections stop carrying a private copy of the tab styles (7px padding vs 8/9, 13px icons vs 14), so the strip is identical everywhere; `.subtabs` is only a `margin-top` tweak now.
- Pages checked: repository header, Admin, Settings (all four tabs), and a change request conversation.

`./vole workflow check` and `./vole workflow run verify` pass.
