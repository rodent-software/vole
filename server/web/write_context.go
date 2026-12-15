package web

// What a browser write needs before it may touch a store.
//
// Every write handler opens the same way: who is signed in, how large the body
// may be, whether the request carries the session's CSRF token, which repository
// it names, and what that repository's rules say. Resolving that in one place is
// not only shorter: it means a handler cannot forget a step, and the order of the
// steps is the same whether the request is a fragment or a whole form post.

import (
	"net/http"
	"strings"

	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/repo"
)

const (
	// maxFormBody bounds a form that carries prose: an issue, a comment, a change
	// request. It is generous for the writing and small enough that a hostile
	// client cannot make the process hold megabytes.
	maxFormBody = 2 << 20
	// maxSmallForm bounds a form of names and ids: labels, assignees, a role, a
	// repository's settings.
	maxSmallForm = 1 << 20
	// maxTinyForm bounds a form of one value: a ref, a run id, a key, a
	// fingerprint.
	maxTinyForm = 64 << 10
)

// writeContext is the state a write starts from. A handler that has one has
// already passed the session, CSRF, visibility and rule-reading steps.
type writeContext struct {
	Repo *repo.Meta
	ACL  *access.ACL
	// Name is the account the write is attributed to. It comes from the session,
	// never from a form field: that is the point of making the browser
	// authenticate.
	Name string
}

// beginWrite resolves everything a write needs, answering the request itself when
// any step fails. The form is parsed here too, because every write reads it and
// because a failure to parse it is not something a handler should have to repeat.
//
// A repository the viewer may not see answers 404, not 403: a write must not
// confirm that a private repository exists any more than a page may.
func (w *Web) beginWrite(rw http.ResponseWriter, r *http.Request, maxBody int64) (*writeContext, bool) {
	pr, ok := w.beginPost(rw, r, maxBody)
	if !ok {
		return nil, false
	}
	return w.repoWriteContext(rw, r, pr)
}

// beginMultipartWrite is beginWrite for a body that is a file upload. The form is
// not parsed here: a multipart body is the request's whole payload, and reading it
// into form values would either buffer every byte in memory or lose the paths a
// directory upload carries. The handler reads the parts itself and checks the
// CSRF field once it has them, before anything is stored.
// formBodyLimit is the body cap for a prose form: the ordinary text bound,
// raised to the attachment limit only when the browser submitted multipart
// content (a form with an optional file control uses multipart even when no file
// is chosen).
func (w *Web) formBodyLimit(r *http.Request, plain int64) int64 {
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		return w.attachLimit()
	}
	return plain
}

func (w *Web) beginMultipartWrite(rw http.ResponseWriter, r *http.Request, maxBody int64) (*writeContext, bool) {
	pr, ok := w.requireHTMLUser(rw, r)
	if !ok {
		return nil, false
	}
	r.Body = http.MaxBytesReader(rw, r.Body, maxBody)
	return w.repoWriteContext(rw, r, pr)
}

// repoWriteContext resolves the repository and the rules a write is about. It is
// shared by every write so the ACL check and the contributor budget cannot drift
// between a form post and an upload.
func (w *Web) repoWriteContext(rw http.ResponseWriter, r *http.Request, pr *principal) (*writeContext, bool) {
	m, ok := w.open(rw, r)
	if !ok {
		return nil, false
	}
	// A failure to read the rules is a broken instance, not a refusal: answering
	// 403 would blame the account for the server's problem.
	acl, err := m.ACL()
	if err != nil {
		w.serverError(rw, r, "cannot read the access rules: "+err.Error())
		return nil, false
	}
	// Only the untrusted role is budgeted. A repository's pages parse every issue
	// and comment anybody wrote, so a contributor posting in a loop is the case this
	// bounds; a maintainer or admin can already change these rules, push shared
	// branches and run the instance, and slowing their work would bound nobody who
	// could not do worse.
	if writeBudgeted(acl.RoleFor(pr.account.Name)) &&
		!w.limitForm(rw, r, w.limits.write, "write:"+pr.account.Name) {
		return nil, false
	}
	return &writeContext{Repo: m, ACL: acl, Name: pr.account.Name}, true
}

// writeBudgeted reports whether this account's browser writes are counted against
// the contributor budget. Maintainers and admins are trusted roles: the instance's
// threat model treats them as able to write metadata and approve changes already,
// so a write budget would only get in their way. Contribute and runner are the
// untrusted ones, and read-only accounts below them cannot write at all.
func writeBudgeted(role access.Role) bool {
	return !role.AtLeast(access.Maintain)
}

// beginPost resolves a write that is scoped to the account rather than to a
// repository: the key and passkey forms on the account page.
func (w *Web) beginPost(rw http.ResponseWriter, r *http.Request, maxBody int64) (*principal, bool) {
	pr, ok := w.requireHTMLUser(rw, r)
	if !ok {
		return nil, false
	}
	if !w.readForm(rw, r, maxBody) {
		return nil, false
	}
	return pr, true
}

// beginAdminPost is beginPost for an instance-admin form. A non-admin gets the
// same 404 as a missing page, so the surface is not confirmed to exist.
func (w *Web) beginAdminPost(rw http.ResponseWriter, r *http.Request, maxBody int64) (*principal, bool) {
	pr, ok := w.requireInstanceAdmin(rw, r)
	if !ok {
		return nil, false
	}
	if !w.readForm(rw, r, maxBody) {
		return nil, false
	}
	return pr, true
}

// readForm applies the two checks every write makes on its own body and parses
// it. It runs after the caller has established who is posting.
func (w *Web) readForm(rw http.ResponseWriter, r *http.Request, maxBody int64) bool {
	// The bound comes before the parse, so the CSRF check below can read the form
	// value without a client deciding how much of it there is.
	r.Body = http.MaxBytesReader(rw, r.Body, maxBody)
	var err error
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		err = r.ParseMultipartForm(8 << 20)
	} else {
		err = r.ParseForm()
	}
	if err != nil {
		http.Error(rw, "cannot read the form", http.StatusBadRequest)
		return false
	}
	if problem := w.csrfProblem(r); problem != "" {
		http.Error(rw, problem, http.StatusForbidden)
		return false
	}
	return true
}

// The capabilities a write can require. They delegate to capabilities.go so the
// button a page draws and the check a handler makes are the same rule.
func (c *writeContext) canDiscuss() bool             { return canDiscuss(c.ACL, c.Name) }
func (c *writeContext) canOpenChangeRequest() bool   { return canOpenChangeRequest(c.ACL, c.Name) }
func (c *writeContext) canApproveChange() bool       { return canApprove(c.ACL, c.Name) }
func (c *writeContext) canMergeChange() bool         { return canMerge(c.ACL, c.Name) }
func (c *writeContext) canTriage(author string) bool { return canTriage(c.ACL, c.Name, author) }

// fragmentFor renders the section a write came from, with the message the reader
// should see beside the form. The message is an argument because the view carries
// it: the handler does not build the section until a failure actually needs it.
type fragmentFor func(msg string) (template string, data any)

// fail answers a write that did not happen. A browser using HTMX gets the section
// back with the message inside it, so the form keeps what was typed and the reason
// appears where the reader is looking. A plain form POST gets the message as the
// response body with the given status, because there is no page to re-render.
func (w *Web) fail(rw http.ResponseWriter, r *http.Request, status int, msg string, fragment fragmentFor) {
	if fragment != nil && htmxRequest(r) {
		name, data := fragment(msg)
		w.render(rw, name, data, 0)
		return
	}
	http.Error(rw, msg, status)
}

// refuse answers a write the rules do not allow. It never re-renders the section:
// the viewer does not have the control that was posted, so there is nothing to
// put a message beside. A fragment and a form post get the same answer.
func (w *Web) refuse(rw http.ResponseWriter, r *http.Request, msg string) {
	http.Error(rw, msg, http.StatusForbidden)
}
