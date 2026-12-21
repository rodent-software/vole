---
title: "Add profile and account tabs, editable bios, and session controls"
state: closed
author: keenan
created: 2026-12-21T07:10:18Z
labels:
  - web
assignees:
  - keenan
---
Profiles and the account page carry several related gaps from the earlier account UI work: profile pages show all sections in one long page, the account page mixes credentials/sessions with browser-local appearance, and accounts cannot edit a public bio or sign out individual sessions.

Add:

- Profile tabs (`Overview`, `Repositories`, `Activity`) with a previewed recent activity feed, full filterable activity, and a Markdown bio rendered through the same sanitizer and mention linker as issue bodies.
- Account tabs (`Profile`, `Security`, `Appearance`) with a bio editor, credential/session notices, and per-session sign-out plus “Sign out other sessions” controls scoped to the signed-in account.
- Account-page polish from the same work: inline passkey rename, compact/ghost row actions, shortened identifiers with copy buttons, collapsible add-credential forms, accessible flash/error roles, passkey ceremony busy labels, and matching release/admin action buttons.

The existing device-enrollment links, account form error recovery, and mobile table layouts stay intact.
