# Instance customization

The repository named by `instance_repo` supplies the instance introduction,
styles, favicon, and static assets. It is an ordinary private repository by
default; visitors can receive its designated public files without receiving
repository access. For setup, see
[Customizing the instance](../configuration.md#customizing-the-instance).

## Customization paths

| Path | What it does |
|---|---|
| `profile/README.md` | Sanitized Markdown introduction above the repository list |
| `profile/private/README.md` | Replaces the introduction for signed-in viewers |
| `profile/custom.css` | Styles loaded after built-in and selected theme styles |
| `profile/themes/<id>.css` | One self-describing selectable theme per file |
| `profile/favicon.svg` | Replaces the favicon links |
| `assets/` | Files served at `/-/static/custom/assets/` |

Other files are ignored. Assets are limited to CSS, images, and fonts;
same-origin scripts are not accepted as customization. Push changes to publish
them. Vole reloads the snapshot within a few seconds and keeps the previous
snapshot when loading fails. An empty `profile/README.md` removes the
introduction body.

`instance_name` controls the landing-page heading, document titles, and brand
link's accessible name. It does not rename the Vole software or replace its
brand mark.

### Images in the introduction

A relative destination in the introduction is a path in the customization
repository. Only a destination under `assets/` becomes a link, because that is
the namespace the instance serves as files. Point at a picture by its path
there: `assets/logo.png`, or `../assets/light/logo.png` from
`profile/README.md`.

An `assets/` destination becomes `/-/static/custom/assets/...`; a relative link
to anything else, and an absolute or external URL, stays as written. The public
and private introductions resolve the same way, so one image serves both readers.

## Theming

`profile/custom.css` loads after `vole.css`, `everforest.css`, `palettes.css`,
and the selected theme pack. Override design tokens instead of copying component
rules so layout, contrast, and responsive behavior remain intact.

The Appearance picker includes built-in Everforest variants, Catppuccin Mocha
and Latte, Nord, Solarized Light, Rosé Pine Moon and Dawn, Kanagawa Wave,
Dracula, Tokyo Night, and Ayu Light, followed by instance theme packs.

### Theme packs

Each file under `profile/themes/` defines one theme. Its file name supplies both
the id and a human-readable label: `acme-ocean.css` becomes **Acme Ocean**.

```css
/* profile/themes/acme-ocean.css */
:root[data-theme="acme-ocean"] {
  color-scheme: dark;
  --bg: #0b1720;
  --bg-panel: #102433;
  --bg-raised: #163041;
  --fg: #d7e8f0;
  --fg-muted: #8fb0c0;
  --fg-faint: #6f8f9f;
  --accent: #38bdf8;
  --accent-fg: #04121a;
  --accent-soft: color-mix(in srgb, var(--accent) 14%, transparent);
}
```

A light theme must set `color-scheme: light` and light surface and text tokens:

```css
/* profile/themes/acme-paper.css */
:root[data-theme="acme-paper"] {
  color-scheme: light;
  --bg: #fffdf7;
  --bg-panel: #f8f3e8;
  --bg-raised: #f1eadc;
  --fg: #2b2a26;
  --fg-muted: #6b675d;
  --fg-faint: #8d887c;
  --accent: #9a5b13;
  --accent-fg: #fffdf7;
  --accent-soft: color-mix(in srgb, var(--accent) 14%, transparent);
}
```

Theme ids use lowercase letters, digits, and dashes and are at most 41
characters. They cannot collide with `system`, `nord`, `dracula`, `tokyo-night`,
or names beginning with `everforest-`, `catppuccin-`, `solarized-`, `rose-pine-`,
`kanagawa-`, or `ayu-`. An invalid file fails snapshot loading and leaves the
previous theme active.

Every theme file is linked on every page, so keep theme packs small. A reader's
selection lives in browser `localStorage`, not in the account database. Deleting
a selected theme returns that browser to System.

### Design tokens

Scope overrides to `:root[data-theme]`, not plain `:root`. Built-in selectors
such as `:root[data-theme^="everforest-"]` are more specific than `:root` and
would otherwise win.

```css
:root[data-theme] {
  --accent: #c678dd;
  --accent-soft: color-mix(in srgb, var(--accent) 14%, transparent);
  --radius: 4px;
  --radius-lg: 6px;
  --page-max: 1200px;
}
```

Use these selectors when a value differs between Everforest dark and light
variants:

```css
:root[data-theme^="everforest-dark"]  { --bg: #101418; }
:root[data-theme^="everforest-light"] { --bg: #fffdf7; }
```

| Group | Tokens |
|---|---|
| Surfaces | `--bg`, `--bg-panel`, `--bg-raised`, `--bg-hover`, `--bg-active`, `--border`, `--border-strong` |
| Text | `--fg`, `--fg-muted`, `--fg-faint` |
| Identity | `--accent`, `--accent-fg`, `--accent-soft` |
| Status | `--good`, `--good-soft`, `--bad`, `--bad-soft`, `--warn`, `--warn-soft`, `--running`, `--merged`, `--merged-soft`, `--status-fg` |
| Shape | `--radius`, `--radius-lg`, `--page-max`, `--page-gutter`, `--search-w` |
| Type | `--font`, `--mono`, `--fs`, `--lh`; leave `--font-scale` to the reader's text-size preference |
| Syntax | `--syn-comment`, `--syn-punctuation`, `--syn-operator`, `--syn-number`, `--syn-string`, `--syn-keyword`, `--syn-function`, `--syn-type`, `--syn-variable`, `--syn-added`, `--syn-deleted` |

When tokens are insufficient, page-level classes include `.panel`, `.readme`,
`.md`, `.repo-card`, `.repo-grid`, `.home-grid`, `.home-rail`, `.repohead`,
`.tabs`, `.chip`, `.label`, `.status`, `.config-table`, `.diff`, and `.blob`.
These classes are not a stable public API; prefer tokens because upgrades can
change markup.
