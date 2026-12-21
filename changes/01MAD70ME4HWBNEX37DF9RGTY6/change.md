---
title: "Make the README a hands-on introduction to Vole"
state: open
author: keenan
base: main
head: 1c20ba9416959daad022c71ff3a9f4534213cb75
head_ref: readme-landing-page
closes:
  - 01MAD6JY418EHNAP4S4DC8D7J7
created: 2026-12-21T21:09:41Z
---
[Preview the README](https://rodent.software/vole/blob/dcbb189f3260a55d59ecd1e744770f6042c403fc/README.md?preview=1)

A first-time visitor can now install Vole, try it locally, or open a real change request before the first image. The new example lets readers search for the issues behind this README with Git alone, even offline after cloning.

The product tour follows the Markdown editor from the original issue to the diff and CI results. Links to four use-case guides replace the general navigation table. The page also explains what stays on the server and where CI runs.

## Verification

- Ran the example in a fresh public HTTPS clone and confirmed the directory listing and example issue title.
- Rendered the README with Vole and checked it at 320, 390, and 1280 pixels. Both images loaded, and all 20 distinct public links returned HTTP 200.
- `git diff --check`, `python3 scripts/check-links.py`, `mkdocs build --strict`, `vole workflow check`, the Go build, vet, and focused Markdown tests passed.

## Checks that remain unresolved

- On unmodified `main` at `0b7cec5b`, `CGO_ENABLED=0 go test ./...` failed in `TestDocumentationThemePaletteMatchesStandardTheme`. The race suite on this branch reported the same failure. The test reads `docs-theme/assets/docs.css`, which the base commit removed.
- The local `vole workflow run verify` lost compiler processes during vet. A retry with `--memory 4G --cpus 3` passed vet, the Go build, and the macOS and Windows cross-builds. The process terminated during Windows packaging before the VM reached the license and vulnerability scans, installer and deployment checks, Markdown links, CLI reference comparison, docs build, and race tests.
