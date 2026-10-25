package web

import (
	"net/http"
	"strings"

	"github.com/rodent-software/vole/forge/access"
	"github.com/rodent-software/vole/metadata"
)

// AllowContributorCI records a maintainer's decision that the current tip of one
// contributor branch may run. The approval is per commit: a new push waits again.
// The queue-side operation is supplied by the server (Web.AllowCI), because the
// web package does not own workflow discovery or the job queue.
func (w *Web) AllowContributorCI(rw http.ResponseWriter, r *http.Request) {
	pr, ok := w.requireHTMLUser(rw, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(rw, r.Body, 64<<10)
	if !w.checkCSRF(r) {
		http.Error(rw, "bad request", http.StatusForbidden)
		return
	}
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	acl, err := m.ACL()
	if err != nil || !acl.CanApprove(pr.account.ID) {
		http.Error(rw, "only a maintainer or admin may allow CI", http.StatusForbidden)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(rw, "cannot read the form", http.StatusBadRequest)
		return
	}
	ref := strings.TrimSpace(r.PostFormValue("ref"))
	if _, ok := access.ContributorRefName(ref); !ok {
		http.Error(rw, "that is not a contributor branch", http.StatusBadRequest)
		return
	}
	tip, err := m.Git().RevParseRaw(ref)
	if err != nil || tip == "" {
		http.Error(rw, "that branch does not exist", http.StatusNotFound)
		return
	}
	if w.AllowCI == nil {
		http.Error(rw, "CI is not wired into this server", http.StatusInternalServerError)
		return
	}
	if err := w.AllowCI(m.Name, ref, tip, pr.account.ID); err != nil {
		http.Error(rw, err.Error(), http.StatusConflict)
		return
	}
	w.audit("web.ci.allow", pr.account.ID, m.Name+" "+ref+" "+tip)
	// The control lives on the change request now, so return there when the form
	// named one. A direct CLI or old-form post still lands on the run history.
	next := "/r/" + m.Name + "/runs"
	if id := strings.TrimSpace(r.PostFormValue("request")); id != "" {
		if req, err := metadata.GetRequest(m.Git(), id); err == nil {
			next = "/r/" + m.Name + "/requests/" + req.ID
		}
	}
	http.Redirect(rw, r, next, http.StatusSeeOther)
}
