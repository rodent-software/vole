package web

// Release file management. Attaching has its own page because a multipart form
// is not a release note: the release page lists the files and links here for the
// file operations. Every write is the same metadata pointer write the CLI makes,
// so a file removed in the browser is indistinguishable from one removed with
// `vole release remove`.

import (
	"fmt"
	"net/http"

	"rodent.software/vole/forge/repo"
	"rodent.software/vole/metadata"
)

type releaseAttachView struct {
	Page
	Name      string
	Tag       string
	Artifacts []metadata.Artifact
	UploadCap int64
	Error     string
	Locked    bool
}

// ReleaseAttachPage is GET /<name>/releases/<tag>/attach. The page is offered by
// the release page as a link, not inline, because a browser upload is a page of
// its own: it has its own body limit, its own refusal messages, and a directory
// control that belongs beside the files rather than under the notes.
func (w *Web) ReleaseAttachPage(rw http.ResponseWriter, r *http.Request) {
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
	t, err := m.Git().Tag(r.PathValue("tag"))
	if err != nil {
		w.notFound(rw, r)
		return
	}
	view := releaseAttachView{
		Page:      w.page(r, m.Name+" · manage files"),
		Name:      m.Name,
		Tag:       t.Name,
		UploadCap: w.attachLimit(),
	}
	status := 0
	if msg := w.releaseRefusal(m, t); msg != "" {
		view.Locked = true
		view.Error = msg
		status = http.StatusConflict
		if !t.Annotated {
			status = http.StatusBadRequest
		}
	} else {
		view.Artifacts = w.releaseArtifacts(r, m, t.Name)
	}
	w.render(rw, "release_attach", view, status)
}

// releaseFileAt finds the attached file the form names.
func (w *Web) releaseFileAt(r *http.Request, m *repo.Meta, tag, name string) (metadata.Artifact, bool) {
	for _, a := range w.releaseArtifacts(r, m, tag) {
		if a.Name == name {
			return a, true
		}
	}
	return metadata.Artifact{}, false
}

// DeleteReleaseFile is POST /<name>/releases/<tag>/files/delete. It removes the
// pointer; the object store keeps the bytes until gc proves nothing else names
// them. The form sits on the release page and on the manage-files page, so the
// action is reachable without a second navigational step.
func (w *Web) DeleteReleaseFile(rw http.ResponseWriter, r *http.Request) {
	ctx, ok := w.beginWrite(rw, r, maxSmallForm)
	if !ok {
		return
	}
	m := ctx.Repo
	if !canMaintain(ctx.ACL, ctx.Name) {
		w.notFound(rw, r)
		return
	}
	tag := r.PathValue("tag")
	path := r.PostFormValue("path")
	t, err := m.Git().Tag(tag)
	if err != nil {
		w.notFound(rw, r)
		return
	}
	if msg := w.releaseRefusal(m, t); msg != "" {
		status := http.StatusConflict
		if !t.Annotated {
			status = http.StatusBadRequest
		}
		w.fail(rw, r, status, msg, nil)
		return
	}
	if err := metadata.ValidArtifactPath(path); err != nil {
		w.fail(rw, r, http.StatusBadRequest, err.Error(), nil)
		return
	}
	if _, found := w.releaseFileAt(r, m, t.Name, path); !found {
		w.fail(rw, r, http.StatusBadRequest, "That file is no longer attached to this release.", nil)
		return
	}
	if err := metadata.RemoveReleasePointers(m.Git(), metadata.Ref, t.Name, []string{path},
		fmt.Sprintf("release: %s remove %s (web)", t.Name, path), ctx.Name); err != nil {
		w.fail(rw, r, http.StatusBadRequest, "cannot remove the file: "+err.Error(), nil)
		return
	}
	w.refreshReleaseEvents(m)
	w.audit("web.release.file.delete", ctx.Name, m.Name, t.Name+": "+path)
	http.Redirect(rw, r, "/"+m.Name+"/releases/"+pathURL(t.Name), http.StatusSeeOther)
}
