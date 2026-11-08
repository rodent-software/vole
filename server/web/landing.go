package web

// The landing page's introduction, edited from the home page itself. The text is
// committed to the instance repository (forge/instancerepo), not written to
// vole.toml: the packaged service cannot write its config file, and the theme
// repository is where a customization belongs. The commit is the history; the
// audit log records who changed the page.
//
// The introduction is markdown written by an instance admin rather than pushed,
// but it still ends up in a page, so it is rendered through the same parser and
// sanitizer as an issue body.

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/rodent-software/vole/core/git"
	"github.com/rodent-software/vole/forge/instancerepo"
)

const (
	// maxIntroBytes bounds the saved markdown. The body bound leaves room for it
	// plus the form overhead.
	maxIntroBytes = 20000
	maxIntroForm  = 64 << 10
)

// SaveHomeIntro answers the introduction card's form on the home page. An empty
// introduction removes profile/README.md, which is how the card's body goes away;
// the markdown is kept as written and rendered on the way out.
func (w *Web) SaveHomeIntro(rw http.ResponseWriter, r *http.Request) {
	pr, ok := w.beginAdminPost(rw, r, maxIntroForm)
	if !ok {
		return
	}
	if w.InstanceRepo == nil || !w.InstanceRepo.Ready() {
		w.serverError(rw, r, "the instance repository is not ready")
		return
	}
	next := normalizeIntro(r.PostFormValue("intro"))
	if len(next) > maxIntroBytes {
		msg := "The introduction is longer than " + strconv.Itoa(maxIntroBytes) + " bytes."
		w.renderIntroEditor(rw, r, next, msg, http.StatusBadRequest)
		return
	}
	m, err := w.Repos.Open(w.InstanceRepo.Name())
	if err != nil {
		w.renderIntroEditor(rw, r, next, "The instance repository could not be opened: "+err.Error(), http.StatusInternalServerError)
		return
	}
	prev := ""
	if snap := w.InstanceRepo.Current(); snap != nil {
		prev = string(snap.Readme)
	}
	if normalizeIntro(prev) == next {
		// Nothing changed: do not add a commit that says nothing.
		http.Redirect(rw, r, "/", http.StatusSeeOther)
		return
	}
	if _, err := git.CommitFilesBy(m.Git(), "refs/heads/"+m.DefaultBranch, func(files map[string][]byte) (string, error) {
		if next == "" {
			delete(files, instancerepo.ReadmePath)
		} else {
			files[instancerepo.ReadmePath] = []byte(next)
		}
		return pr.account.Name, nil
	}, "Update the landing page introduction"); err != nil {
		w.renderIntroEditor(rw, r, next, "The introduction could not be saved: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if err := w.InstanceRepo.Reload(); err != nil && w.Logger != nil {
		w.Logger("instance repository reload after intro save: %v", err)
	}
	w.audit("web.home.intro", pr.account.Name, "", instancerepo.ReadmePath)
	http.Redirect(rw, r, "/", http.StatusSeeOther)
}

// normalizeIntro is the one shape the store and the page agree on: no carriage
// returns, and no whitespace that would render as an empty block.
func normalizeIntro(raw string) string {
	return strings.TrimSpace(strings.ReplaceAll(raw, "\r\n", "\n"))
}

// renderIntroEditor re-renders the home page with the editor open and the
// submitted text still in it, so a rejected save does not make the admin retype
// a paragraph.
func (w *Web) renderIntroEditor(rw http.ResponseWriter, r *http.Request, submitted, msg string, status int) {
	data, err := w.homeView(r, "", true, &submitted, msg)
	if err != nil {
		w.serverError(rw, r, "index unavailable: "+err.Error())
		return
	}
	w.render(rw, "index", data, status)
}
