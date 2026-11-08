---
author: keenan
created: 2026-11-08T20:00:26Z
reply_to: ""
---
Removed `profile/themes/index.json` from the change. The theme file is now the whole declaration:

- Every `profile/themes/<id>.css` is discovered automatically; there is no manifest.
- The file name is the id and the label: `acme-ocean.css` becomes **Acme Ocean**.
- The rules stay scoped to `:root[data-theme="<id>"]`.
- The loader validates the file name, rejects `system` / `everforest-*`, and sorts the picker by label.
- An old `index.json` left in an existing repository is ignored.

The starter repository README, `docs/configuration.md`, and the Admin Configuration path table now describe the file-name convention only. Head moved to `d222b0c`; `./vole workflow run verify` passes.
