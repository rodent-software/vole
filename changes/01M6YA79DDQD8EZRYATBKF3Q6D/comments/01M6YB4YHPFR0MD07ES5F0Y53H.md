---
author: keenan
created: 2026-11-08T19:46:15Z
reply_to: ""
---
Extended the starter `profile/custom.css` after review of the default:

- The old example used a plain `:root` selector, which loses to Everforest's more specific `:root[data-theme^="everforest-"]` token rules. The starter now uses `:root[data-theme]` and explains why.
- It groups the override tokens (surfaces, text, identity, status, shape, type, syntax), shows dark/light blocks, and lists the page-level classes as an escape hatch.
- `docs/configuration.md` now carries the same reference under **Customizing the instance → Theming**, including the warning to leave `--font-scale` to the reader's text-size preset.
- `forge/instance_test.go` checks that a newly seeded repository contains the correct selector.

Head moved to `bc95767`; `./vole workflow run verify` passes.
