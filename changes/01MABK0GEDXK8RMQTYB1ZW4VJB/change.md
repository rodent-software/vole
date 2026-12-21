---
title: "Warn before leaving forms with unsaved edits"
state: open
author: keenan
base: main
head: 5ce9c91c660aa3493ba466881593cba553729612
head_ref: 551-unsaved-changes
closes:
  - 01MABJJHXKQSYWYTVHXQSVYE4T
created: 2026-12-21T06:00:51Z
---
Post forms with editable controls now track dirty input and warn on beforeunload. Normal submissions clear the warning before navigating, successful HTMX writes clear it after the request, and cancelling or escaping inline comment and title editors resets the form and its dirty state. Pages without JavaScript are unchanged.

Verification: go test ./... -count=1; go vet ./...; node --check server/web/static/app.js
