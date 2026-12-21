package web

// Creating a repository is an instance-admin operation because it chooses the
// name that every clone URL will use and the visibility everyone starts with.
// After creation the admin is sent straight to the repository's Settings page,
// where access rules live.

import (
	"net/http"
	"strings"
	"time"

	"rodent.software/vole/forge/repo"
)

type adminRepoNewView struct {
	Page
	Name        string
	Description string
	Visibility  string
	Error       string
}

func (w *Web) adminRepoNewView(r *http.Request, msg string) adminRepoNewView {
	return adminRepoNewView{
		Page:       w.page(r, "New repository"),
		Visibility: string(repo.Private),
		Error:      msg,
	}
}

func (w *Web) AdminNewRepoPage(rw http.ResponseWriter, r *http.Request) {
	if _, ok := w.requireInstanceAdmin(rw, r); !ok {
		return
	}
	w.render(rw, "admin_repo_new", w.adminRepoNewView(r, ""), 0)
}

func (w *Web) CreateAdminRepo(rw http.ResponseWriter, r *http.Request) {
	pr, ok := w.beginAdminPost(rw, r, maxSmallForm)
	if !ok {
		return
	}
	name := strings.TrimSpace(r.PostFormValue("name"))
	visibilityName := strings.TrimSpace(r.PostFormValue("visibility"))
	description := strings.TrimSpace(r.PostFormValue("description"))
	if visibilityName == "" {
		visibilityName = string(repo.Private)
	}

	view := w.adminRepoNewView(r, "")
	view.Name, view.Visibility, view.Description = name, visibilityName, description
	fail := func(msg string) {
		view.Error = msg
		w.render(rw, "admin_repo_new", view, http.StatusBadRequest)
	}

	visibility, err := repo.ParseVisibility(visibilityName)
	if err != nil {
		fail("Choose private or public visibility.")
		return
	}
	m, err := w.Repos.Create(name, repo.CreateOptions{
		Description: description,
		Visibility:  visibility,
		Actor:       pr.account.Name,
	})
	if err != nil {
		fail(err.Error())
		return
	}
	if w.Index != nil {
		if err := w.Index.Upsert(m); err != nil {
			w.serverError(rw, r, "repository created but the index was not updated: "+err.Error())
			return
		}
	}
	w.audit("web.admin.repo.create", pr.account.Name, m.Name, "visibility="+string(visibility))
	http.Redirect(rw, r, "/"+m.Name+"/settings", http.StatusSeeOther)
}

// PinRepo adds a repository to the landing page. Only an instance admin can
// choose what the instance's front door highlights; the write is audited with
// the repository's name so the choice is visible in the record.
func (w *Web) PinRepo(rw http.ResponseWriter, r *http.Request) {
	w.setRepoPin(rw, r, true)
}

// UnpinRepo removes a repository from the landing page.
func (w *Web) UnpinRepo(rw http.ResponseWriter, r *http.Request) {
	w.setRepoPin(rw, r, false)
}

func (w *Web) setRepoPin(rw http.ResponseWriter, r *http.Request, pinned bool) {
	pr, ok := w.beginAdminPost(rw, r, maxSmallForm)
	if !ok {
		return
	}
	m, err := w.Repos.Meta(r.PathValue("name"))
	if err != nil {
		w.notFound(rw, r)
		return
	}
	if w.Pins == nil {
		w.serverError(rw, r, "repository pins are unavailable right now")
		return
	}
	if pinned {
		err = w.Pins.Pin(m.ID, pr.account.Name, time.Now().UTC())
	} else {
		_, err = w.Pins.Unpin(m.ID)
	}
	if err != nil {
		w.serverError(rw, r, "cannot update pinned repositories: "+err.Error())
		return
	}
	action := "web.admin.repo.pin"
	if !pinned {
		action = "web.admin.repo.unpin"
	}
	w.audit(action, pr.account.Name, m.Name, "")
	http.Redirect(rw, r, pinNext(r.PostFormValue("next")), http.StatusSeeOther)
}

// pinNext keeps the reader on the page the pin form came from, but only for a
// same-origin path. A missing or malformed next returns to the directory.
func pinNext(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "/-/repos"
	}
	next := safeNext(raw)
	if next == "/" && raw != "/" {
		return "/-/repos"
	}
	return next
}
