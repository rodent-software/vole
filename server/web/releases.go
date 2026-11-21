package web

// Release pages. A release is an annotated tag, so this file reads refs/tags and
// nothing else: the notes are the tag message and the tarball is generated from
// the tag's tree when it is asked for. There is no release table to keep in sync
// with the repository, and no stored tarball that can disagree with the tag.

import (
	"bytes"
	"fmt"
	"html/template"
	"io"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"rodent.software/vole/core/git"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/metadata"
)

// releaseArtifacts returns the files attached to a tag. The index answers from
// the metadata branch it was built from; a server without an index, or one whose
// refresh failed, reads the pointers directly.
func (w *Web) releaseArtifacts(r *http.Request, m *repo.Meta, tag string) []metadata.Artifact {
	if w.Index != nil {
		if err := w.ensureIndex(memoOf(r), m); err == nil {
			if list, err := w.Index.Artifacts(m.ID, tag); err == nil {
				return list
			}
		}
	}
	list, _ := metadata.ListReleaseArtifacts(m.Git(), tag)
	return list
}

// archiveConc bounds concurrent archives. Plain tar streams at ~1 GiB/s while gzip
// is single-threaded per stream, and eight concurrent gzipped archives of a 100 MiB
// tree cost 13 s of CPU. Both spawn git and stream for as long as the client reads,
// so both take a slot: plain tar is cheaper, not free. Queueing a request is better
// than making every request late.
const archiveConc = 4

type releasesView struct {
	Page
	Name           string
	Tags           []git.Tag
	Lightweight    int
	Channels       []channelRow
	ChannelsByTag  map[string][]string
	Editable       map[string]bool
	AnyEditable    bool
	CanManage      bool
	ManageChannels bool
	Pager          pager
}

func (w *Web) releasesView(r *http.Request, m *repo.Meta, tags []git.Tag) releasesView {
	light := 0
	byName := make(map[string]git.Tag, len(tags))
	for _, t := range tags {
		if !t.Annotated {
			light++
		}
		byName[t.Name] = t
	}

	// Channels live on this page: their section keeps the metadata, and a badge
	// on the target tag row says which release each name follows. One pass over
	// the list also finds a dangling target, which a per-tag lookup cannot.
	list := w.channels(m)
	rows := make([]channelRow, 0, len(list))
	byTag := make(map[string][]string, len(list))
	// named is every channel target, dangling included: a channel whose object no
	// longer matches still names the release, and the push gate still refuses to
	// change it, so the list must not offer the link.
	named := make(map[string]bool, len(list))
	for _, ch := range list {
		named[ch.Release] = true
		t, ok := byName[ch.Release]
		ok = ok && channelTargetFromTag(t, ch)
		rows = append(rows, channelRow{
			Channel:  ch,
			Target:   ch.Release,
			Dangling: !ok,
			Body:     w.renderMarkdown(m.Name, ch.Description),
		})
		if ok {
			byTag[ch.Release] = append(byTag[ch.Release], ch.Name)
		}
	}

	canManage := w.canManageReleases(r, m)
	// A release a channel names cannot be edited, so the list does not offer the
	// link. Every tag is decided from the channel rows already in hand: the rule
	// that hides the link is the rule the handler enforces. AnyEditable doubles as
	// "this viewer gets that column at all" and is decided from every tag, not
	// just the current page, so the column does not vanish between pages.
	editable := make(map[string]bool, len(tags))
	anyEditable := false
	for _, t := range tags {
		ok := canManage && t.Annotated && !named[t.Name]
		editable[t.Name] = ok
		anyEditable = anyEditable || ok
	}

	// Channels stay above the list on every page because there are few of them;
	// the tags are what grows, so only the tag list pages. The total is the tag
	// count, and the lightweight note stays a count of the whole repository.
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	pg := newPager(len(tags), listPageSize, page, func(n int) string {
		return releaseListURL(m.Name, n)
	})
	pg.Label = "Release pages"
	from, to := pg.rows()
	tags = tags[from:to]

	return releasesView{
		Page:           w.page(r, m.Name+" · releases"),
		Name:           m.Name,
		Tags:           tags,
		Lightweight:    light,
		Channels:       rows,
		ChannelsByTag:  byTag,
		Editable:       editable,
		AnyEditable:    anyEditable,
		CanManage:      canManage,
		ManageChannels: canManage && w.ChannelStore != nil,
		Pager:          pg,
	}
}

// releaseListURL keeps the page number out of the first page's URL, so the
// canonical list address is the one a reader shares.
func releaseListURL(name string, page int) string {
	if page <= 1 {
		return "/" + name + "/releases"
	}
	return "/" + name + "/releases?page=" + strconv.Itoa(page)
}

func (w *Web) Releases(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	tags, err := m.Git().Tags()
	if err != nil {
		w.serverError(rw, r, "cannot list tags: "+err.Error())
		return
	}
	w.render(rw, "releases", w.releasesView(r, m, tags), 0)
}

func (w *Web) ReleaseView(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	g := m.Git()
	t, err := g.Tag(r.PathValue("tag"))
	if err != nil {
		w.notFound(rw, r)
		return
	}
	// The artifact list is the pointer directory on the metadata branch, not a
	// stored manifest: the same pointers the sweep marks and the hook validates.
	// The index holds the same set, read from the branch it was built from.
	artifacts := w.releaseArtifacts(r, m, t.Name)

	// Archives now resolve pointers, so this is only what decides whether the
	// page needs to say that the contents are real. A pattern in a subdirectory
	// is not detected; the note is a reassurance, so omitting it cannot mislead.
	usesLFS := usesLFS(g, t.Commit)

	// Only an annotated tag has notes of its own; a lightweight tag's message is
	// the commit's subject, which the reader can already see.
	var notes template.HTML
	if t.Annotated && strings.TrimSpace(t.Message) != "" {
		notes = w.renderMarkdown(m.Name, t.Message)
	}

	channelNames := w.channelsForTag(m, t.Name)
	refusal := w.releaseRefusal(m, t)
	canManage := w.canManageReleases(r, m)

	w.render(rw, "release", struct {
		Page
		Name          string
		Tag           git.Tag
		Notes         template.HTML
		UsesLFS       bool
		Artifacts     []metadata.Artifact
		Channels      []string
		CanEdit       bool
		CanAttach     bool
		ChannelLocked bool
	}{
		Page:          w.page(r, m.Name+" · "+t.Name),
		Name:          m.Name,
		Tag:           t,
		Notes:         notes,
		UsesLFS:       usesLFS,
		Artifacts:     artifacts,
		Channels:      channelNames,
		CanEdit:       canManage && refusal == "",
		CanAttach:     canManage && refusal == "",
		ChannelLocked: t.Annotated && len(channelNames) > 0,
	}, 0)
}

// ReleaseArtifact serves one attached file out of the object store. The read
// rule is the clone rule, so a private repository's artifacts are 404 like
// everything else it has, and the bytes come from the same store LFS uses — an
// artifact is not copied anywhere to be downloadable.
func (w *Web) ReleaseArtifact(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	g := m.Git()
	t, err := g.Tag(r.PathValue("tag"))
	if err != nil {
		w.notFound(rw, r)
		return
	}
	name := r.PathValue("path")
	if err := metadata.ValidArtifactPath(name); err != nil {
		w.notFound(rw, r)
		return
	}
	artifacts := w.releaseArtifacts(r, m, t.Name)
	var art *metadata.Artifact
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
	f, size, err := w.LFS.Open(m.Name, art.OID)
	if err != nil {
		// A pointer whose object is gone is a store that lost bytes, not a
		// client mistake; it still cannot be served.
		w.Logger("artifact %s/%s/%s: %v", m.Name, t.Name, name, err)
		w.notFound(rw, r)
		return
	}
	defer f.Close()

	// The object id is the content, so it is the validator: the same bytes can
	// never arrive under a different ETag, and a re-uploaded name cannot serve
	// stale content.
	rw.Header().Set("ETag", `"`+art.OID+`"`)
	rw.Header().Set("Content-Type", artifactType(name))
	rw.Header().Set("X-Content-Type-Options", "nosniff")
	rw.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q",
		releaseSafe(path.Base(name))))
	rw.Header().Set("Cache-Control", w.downloadCacheControl(m))
	// ServeContent handles Range and the conditional request against the ETag
	// above, which is what makes a 100 MiB artifact resumable.
	http.ServeContent(rw, r, releaseSafe(path.Base(name)), time.Time{}, f)
	_ = size
}

// artifactType names the type from the extension and refuses to guess HTML: an
// artifact is downloaded, never rendered on this origin, so a wrong type costs
// nothing while a right one saves the reader a step.
func artifactType(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".html", ".htm", ".svg", ".xml":
		return "application/octet-stream"
	}
	if t := mime.TypeByExtension(path.Ext(name)); t != "" {
		return t
	}
	return "application/octet-stream"
}

func (w *Web) ReleaseTar(rw http.ResponseWriter, r *http.Request) {
	w.releaseArchive(rw, r, "tar")
}

func (w *Web) ReleaseTarGz(rw http.ResponseWriter, r *http.Request) {
	w.releaseArchive(rw, r, "tar.gz")
}

func (w *Web) releaseArchive(rw http.ResponseWriter, r *http.Request, format string) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	g := m.Git()
	t, err := g.Tag(r.PathValue("tag"))
	if err != nil {
		w.notFound(rw, r)
		return
	}

	// Both formats spawn git and stream for as long as the client reads, so both take
	// a slot from the same pool. Plain tar is cheaper than gzip but not free, and an
	// unbounded number of either is the thing the bound exists for.
	if w.sem != nil {
		w.sem <- struct{}{}
		defer func() { <-w.sem }()
	}

	contentType, ext := "application/x-tar", ".tar"
	if format == "tar.gz" {
		contentType, ext = "application/gzip", ".tar.gz"
	}
	// The bytes are a function of the tag object, the format, and the archive
	// implementation. The tag object id plus a version suffix is the validator: a
	// re-tagged name changes the ETag, and so does a change in how the archive is
	// built (resolving LFS pointers, for example), so a cached pointer tarball
	// cannot be served after the fix.
	const archiveVersion = "2"
	etag := `"` + releaseSafe(t.OID) + "-" + strings.ReplaceAll(format, ".", "") + "-" + archiveVersion + `"`
	rw.Header().Set("ETag", etag)
	rw.Header().Set("Cache-Control", w.downloadCacheControl(m))
	rw.Header().Set("Content-Type", contentType)
	// Always an attachment: an archive is not a document, and serving one that a
	// browser might render would put other people's bytes on this origin.
	rw.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q",
		releaseSafe(m.Name)+"-"+releaseSafe(t.Name)+ext))
	rw.Header().Set("X-Content-Type-Options", "nosniff")
	if match := r.Header.Get("If-None-Match"); match != "" && strings.Contains(match, etag) {
		rw.WriteHeader(http.StatusNotModified)
		return
	}
	if r.Method == http.MethodHead {
		return
	}

	prefix := releaseSafe(m.Name) + "-" + releaseSafe(t.Name) + "/"
	if err := g.ArchiveResolvingLFS(rw, t.Commit, format, prefix, w.lfsResolver(m.Name)); err != nil {
		// Headers are already on the wire, so the reader gets a cut archive; the
		// log is the only place left to say so.
		w.Logger("archive %s %s: %v", m.Name, t.Name, err)
	}
}

// lfsResolver turns a pointer's object id into the stored bytes. Nil when the
// instance has no store, which keeps Archive's old behaviour for embedders and
// tests that build a Web without one.
func (w *Web) lfsResolver(repo string) git.LFSResolver {
	if w.LFS == nil {
		return nil
	}
	return func(oid string, size int64) (io.ReadCloser, error) {
		f, stored, err := w.LFS.Open(repo, oid)
		if err != nil {
			return nil, err
		}
		if stored != size {
			f.Close()
			return nil, fmt.Errorf("stored object is %d bytes, the pointer says %d", stored, size)
		}
		return f, nil
	}
}

// usesLFS reports whether the tree tracks anything through Git LFS. It reads the
// root .gitattributes, which is where `git lfs track` writes its patterns; a
// pattern declared in a subdirectory is not detected, and the note it controls is
// a reassurance, so the omission cannot make it false. Only the head of the file
// is read: a pattern lives on one line, and the file's length is not evidence of
// anything.
func usesLFS(g *git.Repo, commit string) bool {
	const maxGitattributesBytes = 64 << 10
	data, _, err := g.BlobPrefixAt(commit, ".gitattributes", maxGitattributesBytes)
	if err != nil {
		return false
	}
	return bytes.Contains(data, []byte("filter=lfs"))
}

// releaseSafe reduces a repository or tag name to characters that are safe in a
// filename and in a path prefix. A tag may contain "/" and spaces; a download
// filename may not.
func releaseSafe(s string) string {
	var b strings.Builder
	for _, c := range s {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9',
			c == '.', c == '-', c == '_', c == '+':
			b.WriteRune(c)
		default:
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" || out == "." || out == ".." {
		return "release"
	}
	return out
}
