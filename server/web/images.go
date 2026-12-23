package web

// The Images page reads a repository's Paca artifacts branch.
//
// Paca keeps its images on an ordinary branch (refs/heads/paca): an index, one
// manifest per digest, and Git LFS pointers for the content. Vole does not serve
// image bytes here — a client pulls them with Paca over SSH and Git LFS — so this
// page is a read of the store's metadata: what can be pulled, at which digests,
// and from what Git+LFS locator.

import (
	"net/http"

	"rodent.software/vole/core/images"
)

type imagesView struct {
	Page
	Name string
	// Remote is the repository's SSH URL, which every image reference extends.
	Remote string
	// Store is the branch as it was read; nil when the branch does not exist yet.
	Store *images.View
	// Problem is a store that could not be read at all. A single broken tag stays
	// on its row instead.
	Problem string
}

// Images lists the Paca images a repository publishes. Every repository may have
// the branch; a missing branch is the empty state before the first image push.
func (w *Web) Images(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	release, ok := w.gitSlot(rw, r)
	if !ok {
		return
	}
	defer release()
	g, cancel := gitRepo(r, m)
	defer cancel()
	remote := w.sshURL(m.Name)
	store, _, err := images.Read(g, remote)
	view := imagesView{
		Page:   w.page(r, m.Name+" · images"),
		Name:   m.Name,
		Remote: remote,
	}
	if err != nil {
		view.Problem = err.Error()
	} else {
		view.Store = store
	}
	w.render(rw, "images", view, 0)
}
