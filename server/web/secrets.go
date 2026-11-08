package web

// Repository secrets: the settings page half.
//
// The page lists what a repository has — names, versions, who last changed one,
// and when a value was last read — and it sets, replaces and deletes. It never
// renders a value, because there is no way to show one that does not end up in a
// screenshot, a browser cache, or a shoulder. A person who needs the value itself
// runs `vole secret get`.
//
// The capability is the maintainer one, the same as the CLI verb: the accounts
// that can approve work and allow CI are the accounts that own the credentials the
// repository's jobs use.

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/rodent-software/vole/forge/secret"
)

// maxSecretForm bounds the set form. The store's limit is one environment
// variable, but a form body is URL-encoded: a newline is six bytes and a space is
// three, so the body can be several times the value. This is the ceiling, not the
// limit the reader is told about.
const maxSecretForm = 2 << 20

// SaveSecret stores one value, replacing whatever the name held. The form is
// write-only: the response redirects to the list, which shows the name and the new
// version and never the value.
func (w *Web) SaveSecret(rw http.ResponseWriter, r *http.Request) {
	ctx, ok := w.settingsContext(rw, r)
	if !ok {
		return
	}
	if !w.readForm(rw, r, maxSecretForm) {
		return
	}
	name := strings.TrimSpace(r.PostFormValue("secret_name"))
	// A browser submits a textarea with CRLF line ends. A value with a stray CR in
	// it is a different value from the one the person pasted, so the form's line
	// ends become the ones a file has.
	value := strings.ReplaceAll(r.PostFormValue("secret_value"), "\r\n", "\n")
	value = strings.ReplaceAll(value, "\r", "\n")

	if err := secret.ValidateName(name); err != nil {
		w.secretFailure(rw, r, ctx, sentence(err.Error()))
		return
	}
	if w.Secrets == nil {
		w.secretFailure(rw, r, ctx, "This instance has no secret store.")
		return
	}
	version, err := w.Secrets.Set(ctx.m.ID, name, value, ctx.pr.account.Name)
	if err != nil {
		w.secretFailure(rw, r, ctx, sentence(err.Error()))
		return
	}
	w.redirectSecrets(rw, r, ctx, fmt.Sprintf("%s v%d", name, version), "")
}

// DeleteSecret forgets one value.
func (w *Web) DeleteSecret(rw http.ResponseWriter, r *http.Request) {
	ctx, ok := w.settingsContext(rw, r)
	if !ok {
		return
	}
	if !w.readForm(rw, r, maxSmallForm) {
		return
	}
	name := strings.TrimSpace(r.PostFormValue("secret_name"))
	if err := secret.ValidateName(name); err != nil {
		w.secretFailure(rw, r, ctx, sentence(err.Error()))
		return
	}
	if w.Secrets == nil {
		w.secretFailure(rw, r, ctx, "This instance has no secret store.")
		return
	}
	if err := w.Secrets.Delete(ctx.m.ID, name, ctx.pr.account.Name); err != nil {
		if errors.Is(err, secret.ErrNotFound) {
			w.secretFailure(rw, r, ctx, "There is no secret named "+name+" in this repository.")
			return
		}
		w.secretFailure(rw, r, ctx, sentence(err.Error()))
		return
	}
	w.redirectSecrets(rw, r, ctx, "", name)
}

func (w *Web) redirectSecrets(rw http.ResponseWriter, r *http.Request, ctx *settingsContext, saved, deleted string) {
	target := "/r/" + ctx.m.Name + "/settings?tab=secrets#secrets"
	switch {
	case saved != "":
		target = "/r/" + ctx.m.Name + "/settings?tab=secrets&secret_saved=" + url.QueryEscape(saved) + "#secrets"
	case deleted != "":
		target = "/r/" + ctx.m.Name + "/settings?tab=secrets&secret_deleted=" + url.QueryEscape(deleted) + "#secrets"
	}
	http.Redirect(rw, r, target, http.StatusSeeOther)
}

// secretFailure re-renders the page with the message beside the form. The value is
// not echoed back: a refused value is not put into the page that just refused it.
func (w *Web) secretFailure(rw http.ResponseWriter, r *http.Request, ctx *settingsContext, msg string) {
	v := w.settingsView(r, ctx)
	v.focusTab("secrets")
	v.SecretError = msg
	w.render(rw, "settings", v, http.StatusBadRequest)
}

// sentence makes a store error read as a sentence on a page. The store's errors
// are written for a terminal, so a leading lower-case letter is raised; nothing
// else is changed, because the message is the explanation.
func sentence(msg string) string {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return ""
	}
	if first := msg[0]; first >= 'a' && first <= 'z' {
		msg = string(first-'a'+'A') + msg[1:]
	}
	return msg
}
