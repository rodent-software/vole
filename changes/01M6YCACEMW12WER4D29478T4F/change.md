---
title: "Simplify the home page around the instance introduction"
state: merged
author: keenan
base: main
head: 164ad9f58199497f55bd6ae5a6ab8bca27618d9d
head_ref: home-intro-simple
created: 2026-11-08T20:06:42Z
merged_base: c14fc7782090a002e76584ff4a0a38a28cc78f09
merged_head: c980fe53848935d894e234de9f92f6f035d1c2e3
merged_by: keenan
merged_at: 2026-11-08T20:12:08Z
---
## What

Simplify the landing page around the instance introduction:

- Remove the page header (`hero`) and its instance-name heading, sign-in links, and New repository button. The top bar already has sign-in, and the introduction is the better place for the instance identity.
- Move **New repository** into the **Repositories** section heading, beside the list it creates.
- Remove the introduction card's header (`Introduction` and the pencil) and the in-page editor.
- Delete the `POST /` handler, its editor code, the `/?edit=1` path, and the tests that covered it.
- Keep the setup hint for an instance admin whose instance repository does not exist yet.

## Why

The header repeated what the introduction is for and made the page say the instance name twice. The introduction is now `profile/README.md` in the instance repository, which is edited and pushed like every other customization, so a second editor on the home page was redundant.

## Docs

`docs/configuration.md` and `docs/operations.md` now say the introduction is edited by pushing and no longer mention `web.home.intro` or the home-page pencil.

## Checks

`./vole workflow run verify` passes.
