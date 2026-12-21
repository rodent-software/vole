---
title: "Warn before leaving forms with unsaved edits"
state: merged
author: keenan
base: main
head: 5ce9c91c660aa3493ba466881593cba553729612
head_ref: 551-unsaved-changes
closes:
  - 01MABJJHXKQSYWYTVHXQSVYE4T
created: 2026-12-21T06:00:51Z
merged_base: 45086986b7b627081bb6ad918be28f97d3409178
merged_head: e8cb79896835a14f129f2e98dcfc82220163a861
merged_by: keenan
merged_at: 2026-12-21T06:48:11Z
---
Post forms with editable controls now track dirty input and warn on beforeunload. Normal submissions clear the warning before navigating, successful HTMX writes clear it after the request, and cancelling or escaping inline comment and title editors resets the form and its dirty state. Pages without JavaScript are unchanged.

Verification: go test ./... -count=1; go vet ./...; node --check server/web/static/app.js
