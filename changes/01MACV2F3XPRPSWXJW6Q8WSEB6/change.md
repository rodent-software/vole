---
title: "Add social preview metadata to forge pages"
state: merged
author: keenan
base: main
head: f136313e6b6ad972f98d83a08b6fa9fca4d3e709
head_ref: social-link-preview
closes:
  - 01MACTZBPMEKVV9SKQP9Y851A8
created: 2026-12-21T17:40:59Z
merged_base: 453f4ebad7dfc754d0c1a9ce800766ebc00035db
merged_head: f136313e6b6ad972f98d83a08b6fa9fca4d3e709
merged_by: keenan
merged_at: 2026-12-21T17:43:20Z
---
Adds link-preview metadata to every full HTML page: a meta description, canonical URL, Open Graph tags, and Twitter card tags.

Descriptions come from the repository description when one exists, otherwise the first text paragraph of the instance introduction, with a generic forge summary as the fallback. Preview titles lead with the page title, or the instance name on the home page. The preview image is the built-in 1200×630 social card served at `/-/static/social-card.png`; instance customization is unchanged.

Testing:
- `go test ./server/web ./server`
- `vole workflow check`

![Link preview metadata and unfurl preview](attachments/social-metadata.png)
