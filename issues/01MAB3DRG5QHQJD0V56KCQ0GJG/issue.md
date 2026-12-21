---
title: "Improve sign-in and open-enrollment onboarding"
state: closed
author: keenan
created: 2026-12-21T01:28:28Z
labels:
  - web
assignees:
  - keenan
---
The sign-in and open-registration pages assume visitors already understand passkeys and what an account gives them. The sign-in form requires an account name even though discoverable passkeys do not need one, registration is a single unexplained form, and new accounts are dropped on the home page without a prompt to add the SSH key needed for Git.

Scope:
- Make passkey sign-in work without typing an account name, keeping an optional account-name fallback.
- Turn registration into a two-step flow: choose and validate the permanent name, then explain and create the passkey.
- Show the configured open-registration role's capabilities on the registration page.
- Redirect newly registered accounts to a short welcome page that points them to SSH key setup and explains why it is needed.
- Cover the flows with web tests and update the relevant docs.

Acceptance:
- A returning user can sign in with a discoverable passkey without entering a name.
- A new user sees what their account can do, picks a valid available name, then sees passkey guidance before the browser prompt.
- Registration leads to a welcome page with a direct link to add an SSH key.
- Existing registration, invite, and login ceremonies continue to work.
