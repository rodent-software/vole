---
title: "Add browser and visual tests and UI review workflow"
state: closed
author: keenan
created: 2027-01-01T23:22:08Z
labels:
  - ci
  - testing
  - web
---
Add a real-browser Playwright suite against a seeded Vole instance, committed visual baselines, screenshot capture for UI review, and the Vole run-artifact CLI/SSH support needed by lemming's dedicated UI reviewer.

Scope:
- Browser fixture and functional tests for change-request review UI, HTMX swaps, markdown editor, search palette, and mobile layout.
- Visual baseline comparisons and curated UI screenshot artifact.
- Vole run artifacts and run artifact download commands with scoped job-credential access.
- web-ui and ui-review workflows using the existing rodent-coder account and OpenRouter vision model.
- Fix the textarea autosize CSP inline-style violation caught by the browser tests.

Acceptance: verify and web-ui workflows pass; ui-review triggers on successful browser runs and can inspect ui-screenshots; existing Go tests and e2e browser/visual tests pass.
