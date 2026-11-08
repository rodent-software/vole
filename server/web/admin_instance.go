package web

// The instance repository's admin surface. It is a section of the Configuration
// tab: the values there are read-only host configuration, and this is the one
// repository the instance reads as data. Creating it from here means an operator
// does not have to remember the name or the starter files.

import (
	"net/http"
	"strings"
	"time"

	"github.com/rodent-software/vole/core/git"
)

// instanceRepoView is the Instance repository panel on the Configuration tab.
type instanceRepoView struct {
	Name     string
	Enabled  bool
	Ready    bool
	Commit   string
	Err      string
	ErrAt    time.Time
	CloneURL string
	Created  bool
}

func (w *Web) instanceRepoView(r *http.Request) instanceRepoView {
	name := ""
	if w.Cfg != nil {
		name = strings.TrimSpace(w.Cfg.InstanceRepo)
	}
	created := false
	if r != nil {
		created = r.URL.Query().Get("created") == "1"
	}
	v := instanceRepoView{
		Name:    name,
		Enabled: name != "",
		Created: created,
	}
	if w.InstanceRepo != nil {
		_, commit, errMsg, errAt := w.InstanceRepo.Status()
		v.Name = w.InstanceRepo.Name()
		v.Ready = w.InstanceRepo.Ready()
		v.Commit, v.Err, v.ErrAt = commit, errMsg, errAt
	}
	if w.Cfg != nil && name != "" {
		v.CloneURL = sshURL(w.Cfg.SSHAddr, name)
	}
	return v
}

// CreateInstanceRepo scaffolds the configured repository. If it already exists
// the action only reloads it, so a repository created by hand and an empty one
// are both recoverable from the same button.
func (w *Web) CreateInstanceRepo(rw http.ResponseWriter, r *http.Request) {
	pr, ok := w.beginAdminPost(rw, r, maxSmallForm)
	if !ok {
		return
	}
	name := ""
	if w.Cfg != nil {
		name = strings.TrimSpace(w.Cfg.InstanceRepo)
	}
	if name == "" {
		w.renderAdminTab(rw, r, "configuration", "Set instance_repo before creating the repository.", http.StatusBadRequest)
		return
	}
	if w.Repos == nil {
		w.serverError(rw, r, "the repository store is unavailable")
		return
	}
	created := false
	m, err := w.Repos.Meta(name)
	if err != nil {
		m, err = w.Repos.Create(name, pr.account.Name, "Instance customization: profile README, custom CSS, favicon, and assets")
		if err != nil {
			w.renderAdminTab(rw, r, "configuration", err.Error(), http.StatusBadRequest)
			return
		}
		created = true
	}
	// An existing repository with no commits is still a repository to finish, so
	// the button seeds it rather than failing with "already exists".
	if tip, _ := m.Git().RevParseRaw("refs/heads/" + m.DefaultBranch); tip == "" {
		g := m.Git()
		tree, err := git.WriteFlatTree(g, instanceRepoTemplate(w.instanceName()))
		if err != nil {
			w.serverError(rw, r, "starter files could not be written: "+err.Error())
			return
		}
		commit, err := g.CommitTreeAs(tree, "", "Create the instance repository", pr.account.Name)
		if err != nil {
			w.serverError(rw, r, "starter files could not be committed: "+err.Error())
			return
		}
		if err := g.UpdateRef("refs/heads/"+m.DefaultBranch, commit); err != nil {
			w.serverError(rw, r, "the branch could not be moved: "+err.Error())
			return
		}
		created = true
	}
	if created && w.Index != nil {
		if err := w.Index.Upsert(m); err != nil {
			w.serverError(rw, r, "repository created but the index was not updated: "+err.Error())
			return
		}
	}
	if w.InstanceRepo != nil {
		if err := w.InstanceRepo.Reload(); err != nil && w.Logger != nil {
			w.Logger("instance repository reload after create: %v", err)
		}
	}
	if !created {
		http.Redirect(rw, r, "/admin?tab=configuration", http.StatusSeeOther)
		return
	}
	w.audit("web.admin.instance.repo", pr.account.Name, name, "created")
	http.Redirect(rw, r, "/admin?tab=configuration&created=1", http.StatusSeeOther)
}

// instanceRepoTemplate is the starter tree. The root README explains the fixed
// paths; the profile files give the admin something to edit rather than a blank
// page, and the CSS names the variables worth overriding.
func instanceRepoTemplate(name string) map[string][]byte {
	return map[string][]byte{
		"README.md": []byte(`# Instance customization

This repository customizes the Vole instance. Only these paths are read; other
files are ignored, so this README and any notes can live here too.

    profile/README.md           the landing page introduction (markdown)
    profile/private/README.md   replaces it for signed-in viewers
    profile/custom.css          appended after the built-in stylesheets
    profile/favicon.svg         replaces the built-in favicon
    assets/                     served at /static/custom/assets/

Pushing to ` + "`main`" + ` updates the instance within a couple of seconds. The
repository is private to the instance's admins; the files above are served to
everyone (the private README only to signed-in viewers).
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
