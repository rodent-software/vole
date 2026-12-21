---
title: "Make home repository cards larger and richer"
state: merged
author: keenan
base: main
head: 5bfe5a125aafd8891bb7d64a21013c95d1cc6cae
head_ref: home-repo-cards
closes:
  - 01MACV9KJE2THC5E4WMRJEJ8JP
created: 2026-12-21T17:49:02Z
merged_base: f136313e6b6ad972f98d83a08b6fa9fca4d3e709
merged_head: 5bfe5a125aafd8891bb7d64a21013c95d1cc6cae
merged_by: keenan
merged_at: 2026-12-21T18:12:03Z
---
Makes the repository cards on the home page full-width rows and gives their information a clearer hierarchy.

Card layout:
- **Header**: visibility and repository name, with a compact **Site** button as the only action at the right when the repository has a deployed pages branch. It opens in a new tab.
- **Body**: the repository description.
- **Footer**: branch, open issues, open changes, and latest release chips on the left; language and last-updated metadata on the right.

The repository title link stretches across the card, so the whole card opens the repository without a separate "Open repository" action. The repository header's **Site** button also opens in a new tab. Search results reuse the same card template; profile repository grids stay compact.

Testing:
- `CGO_ENABLED=0 go test ./...`
- `vole workflow check`

Screenshots from a local demo instance with sample repositories:

![Home repository cards](attachments/home-repository-cards-v5.png)

![Repository Site button](attachments/repo-site-button.png)
