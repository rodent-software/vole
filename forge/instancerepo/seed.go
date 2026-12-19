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
    profile/custom.css          instance-wide styles, loaded after vole.css
    profile/favicon.svg         replaces the built-in favicon
    assets/                     served at /-/static/custom/assets/

Edit a file here and push, or open it in the web interface and use the editor.
This repository has the usual pages, history, issues, and change requests. Its
visibility is a repository setting, so an instance admin can publish it or keep
it private.

The files above are served to visitors (the private README only to signed-in
viewers), even when the repository itself is private.

## Styles

Vole has one standard theme. profile/custom.css loads after vole.css, so it
can override any design token for this instance. The CSS file in this repository
lists the token groups and has a starter block ready to edit.
`),
		"profile/README.md": []byte(intro + "\n"),
		"profile/custom.css": []byte(`/* Custom styles. This file is loaded last, after vole.css, so it can override
 * any token in the standard Vole theme.
 *
 * Prefer tokens over rules: a token keeps the layout, contrast, and responsive
 * behaviour that the standard stylesheet already got right.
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

/* Tokens, grouped by what they change:
 *
 *   surfaces   --bg --bg-panel --bg-raised --bg-hover --bg-active
 *              --border --border-strong
 *   text       --fg --fg-muted --fg-faint
 *   identity   --accent --accent-fg --accent-soft
 *   status     --good --good-soft --bad --bad-soft --warn --warn-soft
 *              --running --merged --merged-soft --status-fg
 *   layout     --page-max --page-gutter --search-w
 *   shape      --shape-xs --shape-sm --shape-md --shape-lg --shape-full
 *              --radius --radius-lg
 *   spacing    --space-1 --space-2 --space-3 --space-4 --space-5 --space-6 --space-8
 *   controls   --control-height-sm --control-height --control-height-lg
 *              --control-padding-x --control-padding-x-sm
 *   interaction --focus-ring-color --focus-ring-width --focus-ring-offset
 *              --disabled-opacity --selection-bg
 *   type       --font --mono --fs --lh --text-3xs --text-2xs --text-xs
 *              --text-sm --text-md --text-ui --text-base --text-lg --text-xl
 *              --text-2xl --text-3xl --text-4xl --text-5xl
 *              (--font-scale is the reader's text-size preset: leave it alone)
 *   motion     --motion-fast --motion-normal --ease-standard
 *              --shadow-sm --shadow-md --shadow-lg --scrim
 *   syntax     --syn-comment --syn-punctuation --syn-operator --syn-number
 *              --syn-string --syn-keyword --syn-function --syn-type
 *              --syn-variable --syn-added --syn-deleted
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
