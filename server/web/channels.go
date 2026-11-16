package web

// Release channels. A channel is a mutable server-side pointer to one annotated
// tag; the bytes it serves are the target release's attached files. Nothing here
// knows a package manager: a channel is a stable file tree, and apt/yum layouts
// are directory names in that tree.

import (
	"fmt"
	"html/template"
	"net/http"
	"path"
	"strings"
	"time"

	"rodent.software/vole/core/git"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/channel"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/internal/artifactpath"
	"rodent.software/vole/metadata"
)

// channels returns every channel for a repository. The store is authoritative and
// separate from the derived index, so a channel survives `vole admin index rebuild`.
func (w *Web) channels(m *repo.Meta) []channel.Channel {
	if w.ChannelStore == nil {
		return nil
	}
	list, _ := w.ChannelStore.List(m.ID)
	return list
}

func (w *Web) channel(m *repo.Meta, name string) (channel.Channel, bool) {
	if w.ChannelStore == nil {
		return channel.Channel{}, false
	}
	ch, ok, _ := w.ChannelStore.Get(m.ID, name)
	return ch, ok
}

// channelTargetFromTag reports whether t is the release ch was recorded against.
// An annotated tag is required because a channel is a release alias, and the tag
// object has to match the pointer: a rewritten tag is a different release, not a
// moved channel.
func channelTargetFromTag(t git.Tag, ch channel.Channel) bool {
	return t.Annotated && ch.ReleaseObject != "" && strings.EqualFold(t.OID, ch.ReleaseObject)
}

// channelTarget resolves the release a channel names.
func (w *Web) channelTarget(g *git.Repo, ch channel.Channel) (git.Tag, bool) {
	t, err := g.Tag(ch.Release)
	if err != nil || !channelTargetFromTag(t, ch) {
		return git.Tag{}, false
	}
	return t, true
}

type channelRow struct {
	channel.Channel
	Target   string
	Dangling bool
	Body     template.HTML
}

// SetChannel creates or moves a channel from the browser. It is the form of
// `vole release channel set`: the same maintain check, annotated-tag requirement,
// description bound, and audit record, with the actor taken from the session.
func (w *Web) SetChannel(rw http.ResponseWriter, r *http.Request) {
	ctx, ok := w.beginWrite(rw, r, maxSmallForm)
	if !ok {
		return
	}
	m := ctx.Repo
	if !canMaintain(ctx.ACL, ctx.Name) {
		w.notFound(rw, r)
		return
	}
	if w.ChannelStore == nil {
		w.serverError(rw, r, "the channel store is not available")
		return
	}

	name := strings.TrimSpace(r.PostFormValue("channel"))
	tag := strings.TrimSpace(r.PostFormValue("tag"))
	description := r.PostFormValue("description")
	editing := r.PostFormValue("editing") == "1"

	tags, err := m.Git().Tags()
	if err != nil {
		w.serverError(rw, r, "cannot list tags: "+err.Error())
		return
	}
	view := w.releasesView(r, m, tags)
	view.ChannelForm = channelForm{Name: name, Tag: tag, Description: description, Editing: editing}
	fail := func(msg string) {
		view.ChannelForm.Error = msg
		w.render(rw, "releases", view, http.StatusBadRequest)
	}

	if err := channel.ValidName(name); err != nil {
		fail(err.Error())
		return
	}
	t, err := m.Git().Tag(tag)
	if err != nil {
		fail(fmt.Sprintf("No tag %q in this repository.", tag))
		return
	}
	if !t.Annotated {
		fail(fmt.Sprintf("%s is a lightweight tag; a channel names an annotated release.", tag))
		return
	}
	if len(description) > channel.MaxDescription {
		fail(fmt.Sprintf("The description is limited to %d bytes.", channel.MaxDescription))
		return
	}

	if err := w.auditBefore("web.channel.set", ctx.Name, m.Name, name+" -> "+tag); err != nil {
		w.serverError(rw, r, "cannot record the channel move: "+err.Error())
		return
	}
	if err := w.ChannelStore.Set(m.ID, channel.Channel{
		Name:          name,
		Release:       tag,
		ReleaseObject: t.OID,
		UpdatedBy:     ctx.Name,
		UpdatedAt:     time.Now().UTC(),
		Description:   description,
	}); err != nil {
		w.serverError(rw, r, "cannot save the channel: "+err.Error())
		return
	}
	http.Redirect(rw, r, "/"+m.Name+"/releases#channels", http.StatusSeeOther)
}

// ClearChannel removes a channel from the browser. The release and its files are
// untouched; only the stable name stops resolving.
func (w *Web) ClearChannel(rw http.ResponseWriter, r *http.Request) {
	ctx, ok := w.beginWrite(rw, r, maxTinyForm)
	if !ok {
		return
	}
	m := ctx.Repo
	if !canMaintain(ctx.ACL, ctx.Name) {
		w.notFound(rw, r)
		return
	}
	if w.ChannelStore == nil {
		w.serverError(rw, r, "the channel store is not available")
		return
	}
	name := r.PathValue("channel")
	if err := channel.ValidName(name); err != nil {
		w.notFound(rw, r)
		return
	}
	if _, found, err := w.ChannelStore.Get(m.ID, name); err != nil {
		w.serverError(rw, r, "cannot read the channel: "+err.Error())
		return
	} else if !found {
		w.notFound(rw, r)
		return
	}

	if err := w.auditBefore("web.channel.clear", ctx.Name, m.Name, name); err != nil {
		w.serverError(rw, r, "cannot record the channel change: "+err.Error())
		return
	}
	if _, err := w.ChannelStore.Clear(m.ID, name); err != nil {
		w.serverError(rw, r, "cannot clear the channel: "+err.Error())
		return
	}
	http.Redirect(rw, r, "/"+m.Name+"/releases#channels", http.StatusSeeOther)
}

// ChannelView sends a stable channel URL to the release it currently names. The
// release page is canonical; a channel is a pointer, not a second copy of the
// notes or artifacts.
func (w *Web) ChannelView(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	ch, ok := w.channel(m, r.PathValue("channel"))
	if !ok {
		w.notFound(rw, r)
		return
	}
	t, ok := w.channelTarget(m.Git(), ch)
	if !ok {
		w.notFound(rw, r)
		return
	}
	http.Redirect(rw, r, "/"+m.Name+"/releases/"+t.Name, http.StatusFound)
}

// ChannelFile serves one file from the target release's tree. The channel name is
// the only mutable part: the bytes are an immutable release artifact, so the ETag
// can be the object id while the channel itself revalidates.
func (w *Web) ChannelFile(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	ch, ok := w.channel(m, r.PathValue("channel"))
	if !ok {
		w.notFound(rw, r)
		return
	}
	t, ok := w.channelTarget(m.Git(), ch)
	if !ok {
		w.notFound(rw, r)
		return
	}
	name := r.PathValue("path")
	if err := artifactpath.Valid(name); err != nil {
		w.notFound(rw, r)
		return
	}
	var art *metadata.Artifact
	artifacts := w.releaseArtifacts(r, m, t.Name)
	for i := range artifacts {
		if artifacts[i].Name == name {
			art = &artifacts[i]
			break
		}
	}
	if art == nil || w.LFS == nil {
		w.notFound(rw, r)
		return
	}
	f, _, err := w.LFS.Open(m.Name, art.OID)
	if err != nil {
		w.Logger("channel artifact %s/%s/%s: %v", m.Name, ch.Name, name, err)
		w.notFound(rw, r)
		return
	}
	defer f.Close()

	base := path.Base(name)
	rw.Header().Set("ETag", `"`+art.OID+`"`)
	// A channel file is package bytes, never a page on the forge origin. Forcing
	// octet-stream and an attachment keeps a release from injecting HTML or SVG.
	rw.Header().Set("Content-Type", "application/octet-stream")
	rw.Header().Set("X-Content-Type-Options", "nosniff")
	rw.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", releaseSafe(base)))
	// The channel moves without the bytes changing, so a cache must revalidate.
	// The OID ETag makes that a 304 until the target release changes. A private
	// repository never gets a shared-cache directive.
	rw.Header().Set("Cache-Control", w.channelCacheControl(m))
	http.ServeContent(rw, r, base, time.Time{}, f)
}

// channelCacheControl is downloadCacheControl with revalidation: a channel alias
// can move, so its response is never served from a shared cache without asking.
func (w *Web) channelCacheControl(m *repo.Meta) string {
	acl, err := m.ACL()
	if err == nil && acl.Can("", access.Read) {
		return "public, max-age=0, must-revalidate"
	}
	return "private, no-store"
}

// channelsForTag is the release page's badge list.
func (w *Web) channelsForTag(m *repo.Meta, tag string) []string {
	if w.ChannelStore == nil {
		return nil
	}
	names, _ := w.ChannelStore.ForTag(m.ID, tag)
	return names
}
