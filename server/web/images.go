package web

// The Images page reads a repository's Paca artifacts branch.
//
// Paca keeps its images on an ordinary branch (refs/heads/paca): an index, one
// manifest per digest, and Git LFS pointers for the content. Vole does not serve
// image bytes here — a client pulls them with Paca over SSH and Git LFS — so this
// page is a read of the store's metadata: what can be pulled, at which digests,
// and by what paca:// name.

import (
	"net/http"
	"strings"

	"rodent.software/vole/core/images"
	"rodent.software/vole/forge/config"
)

type imagesView struct {
	Page
	Name string
	// Host is the instance name a paca:// reference starts with.
	Host string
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
	host := w.pacaHost(r)
	store, _, err := images.Read(g, host, m.Name)
	view := imagesView{
		Page: w.page(r, m.Name+" · images"),
		Name: m.Name,
		Host: host,
	}
	if err != nil {
		view.Problem = err.Error()
	} else {
		view.Store = store
	}
	w.render(rw, "images", view, 0)
}

// pacaHost is the instance name a paca:// reference uses. Paca derives its
// reference prefix from the repository's SSH URL, so the host is the one a clone
// names: public_url when the instance configured it, otherwise the SSH listener's
// own address. Without either, the request's host is the only name there is.
func (w *Web) pacaHost(r *http.Request) string {
	if w.Cfg != nil {
		if u, err := config.ParsePublicURL(w.Cfg.PublicURL); err == nil && u != nil {
			if host := u.Hostname(); host != "" {
				return host
			}
		}
		host, _ := splitSSHAddr(w.Cfg.SSHAddr)
		if host != "" && host != "0.0.0.0" && host != "::" {
			return host
		}
	}
	host := r.Host
	if i := strings.LastIndexByte(host, ':'); i > 0 && !strings.Contains(host[i:], "]") {
		host = host[:i]
	}
	return host
}
