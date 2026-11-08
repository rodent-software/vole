package web

// The instance repository's admin surface. It is a section of the Configuration
// tab: the values there are read-only host configuration, and this is the one
// repository the instance reads as data. Creating it from here means an operator
// does not have to remember the name or the starter files.

import (
	"net/http"
	"strings"
	"time"

	"github.com/rodent-software/vole/forge/instancerepo"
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
	m, created, err := instancerepo.Ensure(w.Repos, name, pr.account.Name, pr.account.Name, w.instanceName())
	if err != nil {
		w.renderAdminTab(rw, r, "configuration", err.Error(), http.StatusBadRequest)
		return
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
