package instancerepo

// Creating the repository Vole reads for its presentation. `vole admin init`
// calls Ensure so a new instance starts with a repository an admin can open,
// edit, and push to like any other. The Admin page calls the same function, so
// an instance that predates this behaviour has the same repair path.

import (
	"errors"
	"os"
	"strings"

	"github.com/rodent-software/vole/core/git"
	"github.com/rodent-software/vole/forge/repo"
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
func Ensure(repos *repo.Store, name, owner, author, instanceName string) (*repo.Meta, bool, error) {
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
		m, err = repos.Create(name, owner, DefaultDescription)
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
	tree, err := git.WriteFlatTree(g, Template(instanceName))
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
// the CSS names the variables worth overriding.
func Template(instanceName string) map[string][]byte {
	name := strings.TrimSpace(instanceName)
	if name == "" {
		name = "Vole"
	}
	return map[string][]byte{
		"README.md": []byte(`# Instance customization

This repository customizes the Vole instance. Vole creates it with ` + "`vole admin init`" + ` and
reloads it on a short timer, so a push is live within a couple of seconds.

Only these paths are read; other files are ignored, so this README and any
notes can live here too.

    profile/README.md           the landing page introduction (markdown)
    profile/private/README.md   replaces it for signed-in viewers
    profile/custom.css          appended after the built-in stylesheets
    profile/favicon.svg         replaces the built-in favicon
    assets/                     served at /static/custom/assets/

Edit a file here and push, or open it in the web interface and use the editor.
This repository has the usual pages, history, issues, and change requests. Its
visibility is a repository setting, so an instance admin can publish it or keep
it private.

The files above are served to visitors (the private README only to signed-in
viewers), even when the repository itself is private.
`),
		"profile/README.md": []byte("# " + name + "\n\nTell people what this forge is for. This file is the landing page introduction.\n"),
		"profile/custom.css": []byte(`/* Custom styles, loaded after the built-in stylesheets.
 *
 * The palette is CSS variables; override them here rather than copying rules:
 *   :root {
 *     --accent: #7fbbb3;
 *     --bg: #1e2326;
 *   }
 *
 * The layout is grid and flex, so most re-skins need only values, not selectors.
 */
`),
	}
}
