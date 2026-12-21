---
title: "Refine account profile and credential management"
state: closed
author: keenan
created: 2026-12-21T07:30:31Z
labels:
  - web
assignees:
  - keenan
---
Follow-up refinements to the Account Profile/Security surfaces:

- Remove the Appearance tab and browser text-size preset entirely (script, attribute, CSS scale, docs).
- Use the shared Markdown Write/Preview editor for the profile bio, with a profile-scoped preview endpoint that uses the same sanitizer and mention linker.
- Replace the separate SSH key and passkey tables with one credentials table showing type, editable label, identifier, created, last used, and actions for both credential kinds. SSH keys now store and display created/last-used timestamps, and last use is recorded on SSH handshakes.
- Replace the three inline add forms/tabs with one **Add credential** button and modal offering Public SSH key, Passkey, or Device Link.
- Replace the large Rename button with in-place label editing (label text plus pencil, inline form, Cancel/Escape restores the saved value) for both SSH keys and passkeys.
- Make the Account Profile tab look like a profile form: username, status, join date, and instance role appear as disabled fields beside the bio, and the Account page subtitle is replaced with a short description instead of repeating those fields.
