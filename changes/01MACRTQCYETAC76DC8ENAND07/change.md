---
title: "Lay out account details beside the profile bio"
state: open
author: keenan
base: main
head: 09f92262e798cad955a799cab133f290815ec9b1
head_ref: account-profile-layout
closes:
  - 01MACRSZNJC3E5MFXXSJQNF0KT
created: 2026-12-21T17:01:48Z
---
Reworks the Account → Profile tab so the fixed account facts and the editable bio each have a clear place.

- Uses a two-column profile layout on desktop: a narrow Account details card on the left with Username, Status, Joined, and Instance role stacked vertically, and a wider Profile bio card on the right.
- Removes the redundant Profile heading and restores the #bio anchor targeted by the public profile's Edit bio link.
- Adds a Profile bio heading, short Markdown/@mention hint, and a View public profile link.
- Keeps the details fields disabled and readonly, with full-opacity text for readability instead of faded disabled values.
- Stacks the cards below 820px and lays the four details fields out in two columns on tablets, one column on phones.
- Updates the account page test for the new layout and labels.

Verification: go test ./... -count=1; go vet ./...; go run ./cmd/vole workflow check. Also checked desktop, tablet, and mobile screenshots and confirmed a clean scratch merge with the open modal CR branch (#567).
