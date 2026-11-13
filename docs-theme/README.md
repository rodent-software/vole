# Documentation theme

`mkdocs.yml` sets `custom_dir: docs-theme`, so this directory is the whole
MkDocs theme. It is local on purpose: the docs use the forge's default Everforest
dark/medium palette and typography, and a downloaded theme would add a second
visual language (and another dependency) to keep in step.

| File | What it is |
|---|---|
| `base.html` | Document shell: top bar, page layout, search palette, footer |
| `nav.html` | Recursive sidebar built from `mkdocs.yml`'s `nav` |
| `toc.html` | Recursive "On this page" column from `page.toc` |
| `404.html` | Missing-path page; listed under `theme.static_templates` |
| `assets/docs.css` | Palette tokens, layout, type, tables, code, search, responsive rules |
| `assets/docs.js` | Mobile navigation drawer, search palette, code copy buttons |
| `assets/pygments.css` | Token colours for fenced code, generated (see below) |
| `assets/fonts/` | Lexend and JetBrains Mono WOFF2 subsets, copied from `server/web/static/fonts/` |
| `assets/vole-head*.png` | Brand mark, copied from `server/web/static/` |
| `assets/favicon*` | Favicons, copied from `server/web/static/` |

The page is a shell, not a scrolling document. `body` is one viewport tall with
`overflow: hidden`, the top bar is `position: fixed`, and `.content`, `.sidebar`,
and `.toc` each scroll inside their own column. That is what keeps the bar and
the navigation still while long articles move, and it is why nothing is drawn
under the bar. A new scrollable region needs `overscroll-behavior: contain`, or a
wheel over it chains to whatever is behind it.

Because the article pane owns the scroll, the page footer lives inside `.content`
and travels with the text; `html`'s `scroll-padding-top` no longer applies to
fragment jumps, so the pane carries its own `scroll-padding-top`.

The `:root` block in `assets/docs.css` is the Everforest dark/medium token set
from `server/web/static/everforest.css` with the layout tokens from
`server/web/static/vole.css`. A change to the forge palette belongs in both
places; the docs are intentionally dark-only, so there is no light block to keep
in sync.

`assets/pygments.css` is generated. After changing the token mapping, regenerate
it with the docs requirements installed:

```sh
python3 scripts/gen-pygments-css.py
```

The fonts and brand assets are copies rather than links because
`vole pages deploy` skips symbolic links: the published branch must contain the
files it serves. Their licenses sit beside them in `assets/fonts/`.
