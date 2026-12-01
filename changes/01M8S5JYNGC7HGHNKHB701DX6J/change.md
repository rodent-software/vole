---
title: "Center the sign-in and registration column"
state: merged
author: keenan
base: main
head: e452b63c760465c09f93dce319c6839b5893a0c6
head_ref: fix-396-center-auth-pages
closes:
  - 01M8QBQSVG90REZ7SBMH02J9Q6
created: 2026-12-01T16:04:14Z
merged_base: c888299072b967b86617595aeb2ca97e861c043e
merged_head: 416739b1daeaef64366e125476871d8f2a7c98d5
merged_by: keenan
merged_at: 2026-12-01T16:26:24Z
---
The login, registration and enrollment pages capped their card at 34rem but set only a top margin, so the card sat on the left edge of the page while the topbar and every other page center themselves. It now centers with `margin: 8vh auto 0`; the measure and vertical offset are unchanged, so a phone still gets the card full width minus the 12px gutter.

A new test in server/ui_test.go checks that /-/login, /-/register and /-/invite render their card in the auth column and that the .auth rule keeps both its measure and its auto inline margin.

Verified with `go test ./server/...` and `vole workflow check`; the internal/sshwire failure seen during one run is a flaky socket setup and passes on rerun.
