package instancerepo

// Creating the repository Vole reads for its presentation. `vole admin init`
// calls Ensure so a new instance starts with a repository an admin can open,
// edit, and push to like any other. The Admin page calls the same function, so
// an instance that predates this behaviour has the same repair path.

import (
	"errors"
	"net/url"
	"os"
	"strings"

	"rodent.software/vole/core/git"
	"rodent.software/vole/forge/repo"
)

// DefaultDescription is what the repository list shows before an admin edits
// it.
const DefaultDescription = "Instance customization: profile README, custom CSS, favicon, and assets"

// Ensure creates name when it is missing and seeds the starter tree when it has
// no commits. An existing repository with history is left alone. owner may be
// empty, which creates a private repository that instance admins can still
// administer; author names the commit when the starter files are written.
//
// It reports whether it wrote anything, so a caller can audit a creation
// without inventing its own answer to "was this new?".
func Ensure(repos *repo.Store, name, owner, author string) (*repo.Meta, bool, error) {
	name = strings.TrimSpace(name)
	if name == "" || repos == nil {
		return nil, false, nil
	}
	created := false
	m, err := repos.Meta(name)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, false, err
		}
		m, err = repos.Create(name, repo.CreateOptions{
			Description: DefaultDescription,
			Owner:       owner,
			Actor:       author,
		})
		if err != nil {
			return nil, false, err
		}
		created = true
	}
	g := m.Git()
	tip, err := g.RevParseRaw("refs/heads/" + m.DefaultBranch)
	if err != nil {
		return nil, created, err
	}
	if tip != "" {
		return m, created, nil
	}
	tree, err := git.WriteFlatTree(g, Template(name))
	if err != nil {
		return nil, created, err
	}
	commit, err := g.CommitTreeAs(tree, "", "Create the instance repository", author)
	if err != nil {
		return nil, created, err
	}
	if err := g.UpdateRef("refs/heads/"+m.DefaultBranch, commit); err != nil {
		return nil, created, err
	}
	return m, true, nil
}

// Template is the starter tree. The root README explains the fixed paths; the
// profile files give an admin something to edit rather than a blank page, and
// the CSS names the variables worth overriding. repoName is the repository the
// starter tree is written to, so the introduction can link back to its overview.
func Template(repoName string) map[string][]byte {
	repoName = strings.TrimSpace(repoName)
	// The page supplies the heading (instance_name), so the starter file carries
	// no header of its own: it explains how to replace itself and links to the
	// repository where the other files live.
	intro := "This is the landing page introduction. Tell people what this forge is for."
	if repoName != "" {
		intro = "This is the landing page introduction. To customize it, edit `profile/README.md` in the [" +
			repoName + "](/" + url.PathEscape(repoName) + ") repository; its README lists every file Vole reads."
	}
	return map[string][]byte{
		"README.md": []byte(`# Instance customization

This repository customizes the Vole instance. Vole creates it with ` + "`vole admin init`" + ` and
reloads it on a short timer, so a push is live within a couple of seconds.

Only these paths are read; other files are ignored, so this README and any
notes can live here too.

    profile/README.md           the landing page introduction (markdown)
    profile/private/README.md   replaces it for signed-in viewers
    profile/custom.css          instance-wide styles, loaded after the theme
    profile/themes/<id>.css     one stylesheet per theme in Account -> Appearance
    profile/favicon.svg         replaces the built-in favicon
    assets/                     served at /-/static/custom/assets/

Edit a file here and push, or open it in the web interface and use the editor.
This repository has the usual pages, history, issues, and change requests. Its
visibility is a repository setting, so an instance admin can publish it or keep
it private.

The files above are served to visitors (the private README only to signed-in
viewers), even when the repository itself is private.

## Themes

The Account page's Appearance picker lists the built-in Everforest variants and
every CSS file in profile/themes/. A theme is self-describing: its file name is
the id and the label, and its rules are scoped to that id. Add one by creating
the stylesheet:

    profile/themes/acme-ocean.css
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

    profile/themes/acme-paper.css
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

The file name becomes the id and the label: acme-ocean.css is the "Acme Ocean"
theme. It must use lowercase letters, digits, and dashes, and cannot collide with
a built-in value: system, nord, dracula, tokyo-night, or a name starting with
everforest-, catppuccin-, solarized-, rose-pine-, kanagawa-, or ayu-. Each stylesheet is
loaded after the built-in sheets and before profile/custom.css, and its rules
apply only while that theme is selected. Set color-scheme and the tokens the
theme changes: a light theme needs color-scheme: light and light surface and
text tokens.

profile/custom.css applies to every theme, so keep instance-wide overrides
there and put a selectable palette in profile/themes/<id>.css. Keep each theme
file small: every theme is linked on every page.

The picker stores the choice in the browser, not on the account. A theme whose
file is deleted falls back to System the next time the page loads.
`),
		"profile/README.md": []byte(intro + "\n"),
		"profile/custom.css": []byte(`/* Custom styles. This file is loaded last: after vole.css, everforest.css, and
 * any profile/themes/<id>.css, so it can override every theme.
 *
 * For a palette that appears in Account -> Appearance, add
 * profile/themes/<id>.css; its file name is the id and label. This file is for
 * overrides that apply no matter which theme is selected.
 *
 * Prefer tokens over rules: a token keeps the layout, contrast, and responsive
 * behaviour that the built-in sheets already got right.
 *
 * Use :root[data-theme], not plain :root. Everforest sets its tokens on
 * :root[data-theme^="everforest-"], which is more specific than :root, so a
 * plain :root override can lose even though this file loads later.
 */

:root[data-theme] {
  /* Uncomment one line at a time and reload the page.
   *
   * --accent: #c678dd;
   * --accent-soft: color-mix(in srgb, var(--accent) 14%, transparent);
   * --radius: 4px;
   * --radius-lg: 6px;
   * --page-max: 1200px;
   * --font: ui-sans-serif, system-ui, sans-serif;
   */
}

/* A value that has to differ between dark and light modes belongs in one of
 * these blocks. They match every Everforest variant.
 *
 * :root[data-theme^="everforest-dark"]  { --bg: #101418; }
 * :root[data-theme^="everforest-light"] { --bg: #fffdf7; }
 */

/* Tokens, grouped by what they change:
 *
 *   surfaces  --bg --bg-panel --bg-raised --bg-hover --bg-active
 *             --border --border-strong
 *   text      --fg --fg-muted --fg-faint
 *   identity  --accent --accent-fg --accent-soft
 *   status    --good --good-soft --bad --bad-soft --warn --warn-soft
 *             --running --merged --merged-soft --status-fg
 *   shape     --radius --radius-lg --page-max --page-gutter --search-w
 *   type      --font --mono --fs --lh
 *             (--font-scale is the reader's text-size preset: leave it alone)
 *   syntax    --syn-comment --syn-punctuation --syn-operator --syn-number
 *             --syn-string --syn-keyword --syn-function --syn-type
 *             --syn-variable --syn-added --syn-deleted
 */

/* If a token cannot express the change, these page-level classes cover most
 * re-skins. They are not a public API; an upgrade may move markup, so prefer
 * tokens when one exists.
 *
 *   .panel .readme .md .repo-card .repo-grid .home-grid .home-rail
 *   .repohead .tabs .chip .label .status .config-table .diff .blob
 */
`),
	}
}
