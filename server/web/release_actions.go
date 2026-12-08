package web

// Creating a release is creating an annotated tag, so the tag remains the whole
// release. The web form exists to make the notes, the target commit, and the
// tagger explicit; it does not introduce a second release record. Editing notes
// moves the tag as a new tag object, which is allowed at any time — a release is
// mutable — except while a channel targets it, because that channel's URL is the
// promise that this release stays what it is.

import (
	"fmt"
	"net/http"
	"sort"
	"strings"

	"rodent.software/vole/core/git"
	"rodent.software/vole/core/images"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/internal/format"
	"rodent.software/vole/metadata"
)

const maxReleaseNoteBytes = 64 << 10

// releaseTargets is the new-release picker: the refs a tag can be created on,
// grouped so a branch and a tag with the same name are not the same choice.
type releaseTargets struct {
	Branches []string
	Tags     []string
}

type releaseFormView struct {
	Page
	Name    string
	Tag     string
	Target  string
	Notes   string
	Editing bool
	Locked  bool
	Targets releaseTargets
	Error   string
}

// releaseTargetsFor lists the refs a new release can name. A commit id is still
// a valid target for the CLI, but the browser form offers the names a person can
// recognise; the server resolves whatever the form posts.
func releaseTargetsFor(g *git.Repo) releaseTargets {
	internal := strings.TrimPrefix(metadata.Ref, "refs/heads/")
	entries, err := g.Refs("refs/heads/", "refs/tags/")
	if err != nil {
		return releaseTargets{}
	}
	seen := make(map[string]bool, len(entries))
	var out releaseTargets
	for _, e := range entries {
		switch {
		case strings.HasPrefix(e.Name, "refs/heads/"):
			name := strings.TrimPrefix(e.Name, "refs/heads/")
			if name == "" || name == internal || images.IsBranch(name) || seen["branch:"+name] {
				continue
			}
			seen["branch:"+name] = true
			out.Branches = append(out.Branches, name)
		case strings.HasPrefix(e.Name, "refs/tags/"):
			name := strings.TrimPrefix(e.Name, "refs/tags/")
			if name == "" || seen["tag:"+name] {
				continue
			}
			seen["tag:"+name] = true
			out.Tags = append(out.Tags, name)
		}
	}
	sort.Strings(out.Branches)
	sort.Strings(out.Tags)
	return out
}

// refreshReleaseEvents brings the feed's release rows up to date after the
// browser writes a tag directly on the server. A failure is logged, never
// reported over the release that already exists.
func (w *Web) refreshReleaseEvents(m *repo.Meta) {
	if w.Index == nil {
		return
	}
	if err := w.Index.RefreshTags(m); err != nil && w.Logger != nil {
		w.Logger("web: refresh release events for %s: %v", m.Name, err)
	}
}

// canManageReleases is the read-side half of the release writes: the pages that
// offer the form and the handlers that accept it ask the same capability.
func (w *Web) canManageReleases(r *http.Request, m *repo.Meta) bool {
	acl, err := m.ACL()
	if err != nil {
		return false
	}
	return canMaintain(acl, w.accountName(r))
}

func (w *Web) releaseFormView(r *http.Request, m *repo.Meta, editing bool, tag, target, notes, msg string) releaseFormView {
	return releaseFormView{
		Page: w.page(r, m.Name+" · release"), Name: m.Name,
		Tag: tag, Target: target, Notes: notes, Editing: editing,
		Targets: releaseTargetsFor(m.Git()), Error: msg,
	}
}

// releaseRefusal is the one rule a release edit meets: a lightweight tag has no
// notes, and a channel target is frozen. Returning the reason from one place
// means the button a page draws and the handler that would accept the post agree.
func (w *Web) releaseRefusal(m *repo.Meta, t git.Tag) string {
	if !t.Annotated {
		return "Lightweight tags have no notes to edit."
	}
	names := w.channelsForTag(m, t.Name)
	if len(names) == 0 {
		return ""
	}
	return fmt.Sprintf("%s this release, so it cannot change. "+
		"Point each channel at another release first (`vole release channel set %s <tag>`).",
		channelNamePhrase(names), names[0])
}

// channelNamePhrase is the same sentence the push gate uses, so a browser and a
// push explain the refusal identically: "Channel stable targets" or
// "Channels stable and beta target".
func channelNamePhrase(names []string) string {
	if len(names) == 1 {
		return "Channel " + names[0] + " targets"
	}
	return "Channels " + format.Names(names) + " target"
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
	ctx, ok := w.beginWrite(rw, r, maxSmallForm)
	if !ok {
		return
	}
	m := ctx.Repo
	if !canMaintain(ctx.ACL, ctx.Name) {
		w.notFound(rw, r)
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
			fail("That tag already exists. Choose a new tag name, or edit the notes of the release it names.")
			return
		}
	}
	if err := g.WriteAnnotatedTag(tag, commit, notes, ctx.Name, false); err != nil {
		fail(err.Error())
		return
	}
	w.refreshReleaseEvents(m)
	w.audit("web.release.create", ctx.Name, m.Name, tag)
	http.Redirect(rw, r, "/"+m.Name+"/releases/"+pathURL(tag), http.StatusSeeOther)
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
	if msg := w.releaseRefusal(m, t); msg != "" {
		view.Locked = true
		view.Error = msg
	}
	w.render(rw, "release_form", view, 0)
}

func (w *Web) UpdateRelease(rw http.ResponseWriter, r *http.Request) {
	ctx, ok := w.beginWrite(rw, r, maxSmallForm)
	if !ok {
		return
	}
	m := ctx.Repo
	if !canMaintain(ctx.ACL, ctx.Name) {
		w.notFound(rw, r)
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
	if msg := w.releaseRefusal(m, t); msg != "" {
		fail(msg)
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
	if err := m.Git().WriteAnnotatedTag(t.Name, t.Commit, notes, ctx.Name, true); err != nil {
		fail(err.Error())
		return
	}
	w.refreshReleaseEvents(m)
	w.audit("web.release.edit", ctx.Name, m.Name, t.Name)
	http.Redirect(rw, r, "/"+m.Name+"/releases/"+pathURL(t.Name), http.StatusSeeOther)
}
