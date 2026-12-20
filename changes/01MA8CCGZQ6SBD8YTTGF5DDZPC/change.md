---
title: "Add product visuals to README and docs"
state: merged
author: keenan
base: main
head: 97d4e8bdb89489cbc5a9d510a0ade71ebec2cf89
head_ref: readme-docs-visuals
closes:
  - 01MA8C1W83KABDYXKDFBZGC0E6
created: 2026-12-20T00:07:22Z
merged_base: d957ea4bba2393ca41a9f9dfdffb1825e074ab5b
merged_head: 97d4e8bdb89489cbc5a9d510a0ade71ebec2cf89
merged_by: keenan
merged_at: 2026-12-20T01:37:23Z
---
Update the README and documentation with real product visuals and a social sharing card.

## What changed

- Add screenshots captured from the current live Vole instance:
  - change review (`change-review.webp`) and diff (`change-files.webp`)
  - issue detail (`issue.webp`)
  - verify workflow run (`run.webp`)
  - release `v0.1.0` (`release.webp`)
  - Paca Images tab (`images.webp`)
- Add two static diagrams in the Forge palette:
  - `collaboration-model.webp`: the `main`/`vole` branch split, what a clone carries, and what stays in the instance data directory
  - `one-binary.webp`: `vole serve` capabilities plus the separate `vole runner` host over SSH
- Add a 1200×630 `social-card.png` and emit Open Graph/Twitter metadata from `docs-theme/base.html`; set `site_url` so canonical URLs and previews are absolute.
- README: add the change-review hero, the one-binary diagram, an “A look inside” screenshot set (issue, run, release), include Images in the feature copy, and add a Start here lead-in.
- Docs overview: add the change-files hero, the collaboration and one-binary diagrams, the issue screenshot, Images in the capability table, and a Start lead-in. Correct the runner statement to Paca VMs and guest assets rather than a container runtime.
- Feature pages: add the relevant figure to Issues, Change requests, Workflows, Releases, and Images. Screenshots and diagrams open full size in a new tab.
- Update `docs-theme/README.md` for static figures and the social card.

## Verification

- `PYTHONPATH=. mkdocs build --strict` passed.
- `python3 scripts/check-links.py` passed.
- Built-site check found zero missing local `href`/`src` targets.
- `CGO_ENABLED=0 go test ./...` passed.
- `git diff --check` passed.
- Previewed the docs overview and feature pages at desktop and mobile widths, plus the README rendered through a local Vole instance; all images load and figures render correctly.
- `vole workflow check` reports the pre-existing `guest` field errors in `.vole/workflows/*.yaml` (same as before this branch).
