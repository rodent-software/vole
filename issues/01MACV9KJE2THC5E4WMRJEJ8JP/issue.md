---
title: "Make home repository cards larger and richer"
state: closed
author: keenan
created: 2026-12-21T17:44:53Z
labels:
  - web
assignees:
  - keenan
---
The repository cards on the home page are small two-column tiles, and they mostly show a name, a short description, and a language dot. They do not give a first-time visitor a sense of what is happening in a repository.

Make each home repository card a full-width row in the repository column, and use the extra room to show richer information that is already available without another history walk:

- the latest commit subject, author, and time, linked to the commit; or a clear "No commits yet" state for an empty repository
- the default branch
- the existing language, visibility, and last-activity markers
- the existing open issues, open changes, and latest release chips, plus a link to open the repository
- the existing search results grid uses the same cards and should benefit from the same presentation

Keep the profile repository list unchanged.
