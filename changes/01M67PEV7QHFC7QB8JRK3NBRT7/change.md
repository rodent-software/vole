---
title: "Search every issue, change and comment from the top bar"
state: merged
author: keenan
base: main
head: 1265ea552fb7346628c1e742a63c758c819379c5
head_ref: web/command-palette
created: 2026-10-31T00:41:22Z
merged_base: 389317ee487be3869a33c9ed4d68e209f7e2e7c7
merged_head: 1265ea552fb7346628c1e742a63c758c819379c5
merged_by: keenan
merged_at: 2026-10-31T00:49:27Z
---
# What

The top bar's search is now a launcher for a command palette over issues, change requests and comments. The dialog asks the same index and visibility rule as `/search`: it returns a short ranked list with snippets and a link to the full result page, and it never shows a private repository the viewer cannot read. Arrow keys move, Enter opens, Esc closes, and the launcher names the platform's shortcut (`Ctrl K` or `⌘K`).

The global bar's contents also line up with the page content now, and Home is marked current only on the landing page instead of on every repository page.

# Why

The old field submitted a repository search from the home page only. There was no way to reach an issue, change request or comment from an arbitrary page without going back to `/search`, and the bar still looked editable after that stopped being its job.

# Notes

- The launcher is a button styled like the old field, so the bar does not look like a text input when it is not one.
- The palette fragment is only served to HTMX requests; a direct visit to `/search/palette` redirects to `/search` with the same query.
- Tests cover the fragment, private-repository filtering, the shell wiring, the shortcut marker, and the Home section rule.
- `vole workflow check` and `vole workflow run verify` pass locally.
