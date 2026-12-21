---
title: "Make home repository cards larger and richer"
state: open
author: keenan
base: main
head: d8f70939e378a385611086f6a666338cb6b52faf
head_ref: home-repo-cards
closes:
  - 01MACV9KJE2THC5E4WMRJEJ8JP
created: 2026-12-21T17:49:02Z
---
Makes the repository cards on the home page full-width rows and uses the extra room to show richer information that is already available without another history walk.

Each card now shows:
- the latest commit subject, author, short SHA, and time, linked to the commit; or a "No commits yet" state for an empty repository
- a linked default-branch chip
- the existing language, visibility, and last-activity markers
- the existing open issues, open changes, and latest release chips, plus an "Open repository" link

Search results reuse the same `repo_card` template, so they get the same presentation. The profile repository list keeps its compact grid.

Testing:
- `CGO_ENABLED=0 go test ./...`
- `vole workflow check`

Screenshot from a local demo instance with sample repositories:

![Home repository cards](attachments/home-repository-cards.png)
