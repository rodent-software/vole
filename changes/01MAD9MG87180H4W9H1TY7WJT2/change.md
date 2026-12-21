---
title: "Drop instance customization repository feature"
state: merged
author: keenan
base: main
head: 76e260d3e835b7e5f2d516364938cc3aa5402830
head_ref: drop-instance-customization
created: 2026-12-21T21:55:30Z
merged_base: d9836fc71edb5e1df9fdaa22f826ec6b7d942daa
merged_head: 76e260d3e835b7e5f2d516364938cc3aa5402830
merged_by: keenan
merged_at: 2026-12-21T21:58:49Z
---
Remove the instance repository customization mechanism completely.

- Removed the `instance_repo` setting, the `forge/instancerepo` package, and the config/init seeding path.
- Removed server reload watching, `/admin/instance/repo`, the admin configuration panel, `/-/static/custom/` asset and CSS/favicon overrides, and the home-page introduction rendering.
- Removed the associated markdown introduction helpers, social-description scraping, templates, and CSS rules.
- Deleted `docs/customization.md`, removed all references to customization, and moved the independent media-preview documentation to `docs/previews.md` with updated navigation and links.
- Regenerated `docs/cli.md` for the service help text change.

Verified with `gofmt -l .`, `go vet ./...`, `go build ./...`, `CGO_ENABLED=1 go test -race -count=1 ./...`, `python3 scripts/check-deploy.py`, `python3 scripts/check-links.py`, `mkdocs build --strict`, and `vole workflow check`. The full `vole workflow run verify` VM workflow was not run locally.
