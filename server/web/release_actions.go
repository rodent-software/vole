package web

// Creating a release is creating an annotated tag, so the tag remains the whole
// release. The web form exists to make the notes, the target commit, and the
// tagger explicit; it does not introduce a second release record. Editing notes
// moves the tag as a new tag object, which the release rules allow only until a
// file has been attached.

import (
	"net/http"
	"strings"

	"github.com/rodent-software/vole/forge/access"
	"github.com/rodent-software/vole/forge/repo"
	"github.com/rodent-software/vole/metadata"
)

const maxReleaseNoteBytes = 64 << 10

type releaseFormView struct {
	Page
	Name    string
	Tag     string
	Target  string
	Notes   string
	Editing bool
	Locked  bool
	Refs    []string
	Error   string
}

func (w *Web) canManageReleases(r *http.Request, m *repo.Meta) bool {
	pr := w.principal(r)
	if pr == nil {
		return false
	}
	acl, err := m.ACL()
	return err == nil && acl.RoleFor(pr.account.Name).AtLeast(access.Maintain)
}

func (w *Web) releaseFormView(r *http.Request, m *repo.Meta, editing bool, tag, target, notes, msg string) releaseFormView {
	return releaseFormView{
		Page: w.page(r, m.Name+" · release"), Name: m.Name,
		Tag: tag, Target: target, Notes: notes, Editing: editing,
		Refs: compareRefs(m.Git()), Error: msg,
	}
}

func (w *Web) ReleaseNewPage(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	if _, ok := w.requireHTMLUser(rw, r); !ok {
		return
	}
	if !w.canManageReleases(r, m) {
		w.notFound(rw, r)
		return
	}
	w.render(rw, "release_form", w.releaseFormView(r, m, false, "", m.DefaultBranch, "", ""), 0)
}

func (w *Web) CreateRelease(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	pr, ok := w.requireHTMLUser(rw, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(rw, r.Body, 1<<20)
	if !w.checkCSRF(r) {
		http.Error(rw, "bad request", http.StatusForbidden)
		return
	}
	if !w.canManageReleases(r, m) {
		w.notFound(rw, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(rw, "cannot read the form", http.StatusBadRequest)
		return
	}
	tag := strings.TrimSpace(r.PostFormValue("tag"))
	target := strings.TrimSpace(r.PostFormValue("target"))
	notes := strings.TrimRight(r.PostFormValue("notes"), "\n")
	view := w.releaseFormView(r, m, false, tag, target, notes, "")
	fail := func(msg string) {
		view.Error = msg
		w.render(rw, "release_form", view, http.StatusBadRequest)
	}

	g := m.Git()
	if tag == "new" || tag == "edit" {
		fail("That tag name is reserved by the release pages.")
		return
	}
	if !g.ValidTag(tag) {
		fail("Choose a valid tag name.")
		return
	}
	if strings.TrimSpace(notes) == "" {
		fail("A release needs notes; they are the tag message.")
		return
	}
	if len(notes) > maxReleaseNoteBytes {
		fail("Release notes are limited to 64 KiB.")
		return
	}
	commit, _ := g.RevParse(target)
	if commit == "" {
		fail("That target revision does not exist.")
		return
	}
	if refs, err := g.ListRefs("refs/tags/"); err == nil {
		if _, exists := refs["refs/tags/"+tag]; exists {
			fail("That tag already exists. A release is immutable; choose a new tag name.")
			return
		}
	}
	if err := g.WriteAnnotatedTag(tag, commit, notes, pr.account.Name, false); err != nil {
		fail(err.Error())
		return
	}
	w.audit("web.release.create", pr.account.Name, m.Name+" "+tag)
	http.Redirect(rw, r, "/r/"+m.Name+"/releases/"+pathURL(tag), http.StatusSeeOther)
}

func (w *Web) ReleaseEditPage(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	if _, ok := w.requireHTMLUser(rw, r); !ok {
		return
	}
	if !w.canManageReleases(r, m) {
		w.notFound(rw, r)
		return
	}
	tag := strings.TrimSpace(r.URL.Query().Get("tag"))
	t, err := m.Git().Tag(tag)
	if err != nil {
		w.notFound(rw, r)
		return
	}
	view := w.releaseFormView(r, m, true, t.Name, t.Commit, t.Message, "")
	if !t.Annotated {
		view.Locked = true
		view.Error = "Lightweight tags have no notes to edit."
	} else if metadata.TagWithArtifacts(m.Git(), t.Name) {
		view.Locked = true
		view.Error = "This release has files attached, so it cannot be edited. Attach a new file or publish a new release instead."
	}
	w.render(rw, "release_form", view, 0)
}

func (w *Web) UpdateRelease(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	pr, ok := w.requireHTMLUser(rw, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(rw, r.Body, 1<<20)
	if !w.checkCSRF(r) {
		http.Error(rw, "bad request", http.StatusForbidden)
		return
	}
	if !w.canManageReleases(r, m) {
		w.notFound(rw, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(rw, "cannot read the form", http.StatusBadRequest)
		return
	}
	tag := strings.TrimSpace(r.PostFormValue("tag"))
	notes := strings.TrimRight(r.PostFormValue("notes"), "\n")
	t, err := m.Git().Tag(tag)
	if err != nil {
		w.notFound(rw, r)
		return
	}
	view := w.releaseFormView(r, m, true, t.Name, t.Commit, notes, "")
	fail := func(msg string) {
		view.Error = msg
		w.render(rw, "release_form", view, http.StatusBadRequest)
	}
	if !t.Annotated {
		fail("Lightweight tags have no notes to edit.")
		return
	}
	if metadata.TagWithArtifacts(m.Git(), t.Name) {
		fail("This release has files attached, so it cannot be edited.")
		return
	}
	if strings.TrimSpace(notes) == "" {
		fail("A release needs notes; they are the tag message.")
		return
	}
	if len(notes) > maxReleaseNoteBytes {
		fail("Release notes are limited to 64 KiB.")
		return
	}
	if err := m.Git().WriteAnnotatedTag(t.Name, t.Commit, notes, pr.account.Name, true); err != nil {
		fail(err.Error())
		return
	}
	w.audit("web.release.edit", pr.account.Name, m.Name+" "+t.Name)
	http.Redirect(rw, r, "/r/"+m.Name+"/releases/"+pathURL(t.Name), http.StatusSeeOther)
}
