# Self-hosted fonts

These WOFF2 subsets are served from `/-/static/fonts/` and embedded in the binary.

- **Lexend** (variable, weights 100–900), Latin and Latin-ext subsets.
  Source: Google Fonts, `Lexend` v26.
- **JetBrains Mono** (variable, weights 100–800), normal and italic, Latin and
  Latin-ext subsets. Source: Google Fonts, `JetBrains Mono` v24.

Both families are licensed under the SIL Open Font License 1.1. The full
licenses are beside this file:

- `OFL-Lexend.txt`
- `OFL-JetBrainsMono.txt`

The files are unmodified subsets provided by Google Fonts. Scripts outside the
Latin/Latin-ext ranges fall through to the system stack declared in `--font` and
`--mono` in `../vole.css`.
