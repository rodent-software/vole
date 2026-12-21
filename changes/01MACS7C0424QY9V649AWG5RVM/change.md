---
title: "Rework the sign-in and sign-up layout"
state: merged
author: keenan
base: main
head: 2505f8fd67a5eb9c59e551095ad7effe5437c4b5
head_ref: auth-pages-layout
closes:
  - 01MACS6T664J5P7SH5RS9SGSY3
created: 2026-12-21T17:08:42Z
merged_base: df2ed53d7a14b902d5c3adc45c00655beedc9f59
merged_head: 2505f8fd67a5eb9c59e551095ad7effe5437c4b5
merged_by: keenan
merged_at: 2026-12-21T17:16:14Z
---
Reworks the sign-in and open-registration pages around a two-column form/help layout.

- Adds an auth shell with a main form card and a sidebar of help cards, centered at a readable width on desktop and collapsing to one column below 860px.
- Sign-in gets an icon/title header, a shorter lede, an optional account-name field with a concise hint, a full-width primary action, and the register switch in a divided footer.
- Moves the long sign-in explanations into 'How sign-in works' list items and a 'Signing in on a new device?' help card with the vole passkey enroll command in a code block.
- Registration gets a two-step progress bar, icon headers, the branch-preview callout, and moves the role capability into the help column.
- Step 2 summarizes the chosen account name, presents the device prompt in a callout, keeps the privacy note, and lays out Change name and Create passkey in a balanced action row that stacks on phones.
- Updates auth page tests for the new structure and extends the auth centering test to cover both the split layout and the single-card enrollment layout.

Verification: go test ./... -count=1; go vet ./...; go run ./cmd/vole workflow check; node --check server/web/static/auth.js server/web/static/app.js. Checked desktop, tablet, and mobile screenshots and exercised the real registration step transition, Back button, and restored input focus/value in Chromium.

## Screenshots

### Desktop

Sign in:

![Sign in page at desktop width](attachments/login-desktop.png)

Create an account — step 1:

![Create an account step 1 at desktop width](attachments/register-step1-desktop.png)

Create an account — step 2:

![Create an account step 2 at desktop width](attachments/register-step2-desktop.png)

### Mobile

Sign in:

![Sign in page at mobile width](attachments/login-mobile.png)

Create an account — step 1:

![Create an account step 1 at mobile width](attachments/register-step1-mobile.png)

Create an account — step 2:

![Create an account step 2 at mobile width](attachments/register-step2-mobile.png)
