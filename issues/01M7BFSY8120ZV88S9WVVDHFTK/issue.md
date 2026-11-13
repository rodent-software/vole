---
title: "Link the docs site back to the source repository"
state: closed
author: keenan
created: 2026-11-13T22:17:45Z
labels:
  - web
assignees:
  - keenan
---
The docs site never links back to the repository it documents. `docs/index.md`
tells a reader to work on Vole using `DEVELOPMENT.md` and `CONTRIBUTING.md` "in
the source repository" without saying where that is, and no page of the site
offers a way to reach the code, the issues, or the change requests.

The MkDocs theme is local (`docs-theme/`), so the site needs its own link; no
stock theme behaviour comes with it.

## Scope

- A persistent link to `https://rodent.software/vole` in the theme's top bar,
  visible on every page.
- The URL configured once, in `mkdocs.yml`, rather than baked into a template.
- A link from `docs/index.md`'s "Work on Vole itself" paragraph, which is where
  a would-be contributor reads it.

## Acceptance criteria

- Every rendered page, including the 404 page, carries the link.
- The link has an accessible name; it is not an icon with no text.
- Nothing overflows the top bar at 390px wide.
- Removing `repo_url` from `mkdocs.yml` leaves the site building without the
  link rather than failing.
