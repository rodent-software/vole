---
title: "Move Clone and Site into the repository header"
state: open
author: keenan
base: main
head: 816cc543d34ab52df01c62cfd8878ae70327a21f
head_ref: repo-header-clone-and-site
created: 2026-10-29T16:45:55Z
---
## Why

The Clone control lived in two different tab page headers, and Site lived in two more. Both describe the repository as a whole, not the tab that happens to be open, so they moved around and read as tab actions.

## What changed

- One Clone control in the repository header, right-aligned with the repository name on every repository tab.
- The HTTPS URL and the SSH command each have their own copy button; previously only HTTPS had one.
- Site joins the header only when a site would answer: `pages_domain` is set, the repository is publicly readable, and its `pages_ref` branch (default `pages`) exists. A configured domain alone no longer links to a 404.
- Removed the per-tab Clone popovers and the Overview/Code Site buttons.
- Copy feedback restores `innerHTML`, so the icon survives "Copied" and a repeated click cannot capture "Copied" as the original label.
- Documented the header placement in `docs/ui-plan.md` and the deploy-only Site link in `docs/sites.md`.

## Testing

- `./vole workflow check`
- `./vole workflow run verify` — format, vet, build, govulncheck, packaging, markdown links, and the full test suite
- New `TestHeaderOffersSiteOnlyAfterADeploy` covers the absence of a Site link before the pages branch exists and the correct link after the push.
