---
title: "Make home repository cards larger and richer"
state: open
author: keenan
base: main
head: cc97bd43b5770d209a0eae926dd57d3b3d09f4cf
head_ref: home-repo-cards
closes:
  - 01MACV9KJE2THC5E4WMRJEJ8JP
created: 2026-12-21T17:49:02Z
---
Makes the repository cards on the home page full-width rows and uses the extra room to show richer information without putting the latest commit on the card.

Each card now shows:
- a linked default-branch chip
- the existing language, visibility, and last-activity markers
- the existing open issues, open changes, and latest release chips
- a **Site** link in the metadata line when the repository has a deployed pages branch; the link opens in a new tab

The repository title link stretches across the card, so the whole card opens the repository and there is no separate "Open repository" action in the footer. The repository header's **Site** button also opens in a new tab. Search results reuse the same card template; profile repository grids stay compact.

Testing:
- `CGO_ENABLED=0 go test ./...`
- `vole workflow check`

Screenshots from a local demo instance with sample repositories:

![Home repository cards](attachments/home-repository-cards-v3.png)

![Repository Site button](attachments/repo-site-button.png)
