package web

// The code browser: a persistent file tree beside the file, directory or README
// it has open, plus the commit history for a ref. Only the main pane is replaced
// on navigation; the tree, branch list and latest commit belong to the full page.
//
// The repository overview (overview.go) is the page that summarises a repository;
// this is the page that reads it.

import (
	"bytes"
	"fmt"
	"html/template"
	"io"
	"net"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"rodent.software/vole/core/git"
	"rodent.software/vole/core/images"
	"rodent.software/vole/core/lfs"
	"rodent.software/vole/forge/config"
	"rodent.software/vole/forge/repo"
)

const maxInlineBytes = 1 << 20

// codeView is the data shared by the full code page and the HTMX fragment that
// replaces its main pane. Fields under the blob section are only populated for
// blob views; the tree and shell fields are only populated for full pages.
type codeView struct {
	Page
	Name          string
	Ref           string
	Commit        string
	Count         int
	Branches      []string
	Tags          []string
	OnBranch      bool // ref names a branch, so the branch picker shows it
	OnTag         bool // ref names a tag, so the tag picker shows it
	Latest        []git.Commit
	Tree          []*treeNode
	TreeTruncated bool

	Mode    string
	Path    string
	Parent  string
	Crumbs  []crumb
	Entries []git.Entry

	Readme     template.HTML
	ReadmeName string

	Content      string
	Markdown     template.HTML
	Binary       bool
	Truncated    bool
	LineCut      bool
	Lines        []string
	Language     string
	Size         int64
	LFSMissing   bool
	IsMarkdown   bool
	IsImage      bool
	ImagePreview bool
	IsModel      bool
	ModelFormat  string
	ModelPreview bool
	Preview      bool
}

// Source is the file browser: a persistent tree beside the file it has open. The
// repository overview (Overview) is the page that summarises the repository.
func (w *Web) Source(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	ref := r.URL.Query().Get("ref")
	if ref == "" {
		ref = m.DefaultBranch
	}
	g := m.Git()
	commit, _ := g.RevParse(ref)
	var readme template.HTML
	readmeName := ""
	if commit != "" {
		readme, readmeName = w.readmeAt(m, ref, commit)
	}
	// The README is what the main pane opens with, so it is also the tree row
	// that should look current when no file has been selected yet.
	full := !htmxRequest(r)
	view := w.codeShell(r, m, ref, commit, readmeName, full)
	view.Mode = "overview"
	if commit != "" {
		view.Entries, _ = g.LsTree(commit)
		sortEntries(view.Entries)
		view.Readme, view.ReadmeName = readme, readmeName
		if readmeName != "" {
			view.Path = readmeName
			view.Crumbs = crumbs(readmeName)
		}
	}
	if !full {
		w.render(rw, "code_main", view, 0)
		return
	}
	w.render(rw, "code", view, 0)
}

// codeShell gathers everything the full code page keeps outside the main pane:
// the branch and tag lists, the file tree, the latest commit, and
// contributor-branch state. HTMX fragment requests skip the work they will not
// render.
func (w *Web) codeShell(r *http.Request, m *repo.Meta, ref, commit, active string, full bool) codeView {
	g := m.Git()
	v := codeView{
		Page:   w.page(r, m.Name+" · code"),
		Name:   m.Name,
		Ref:    ref,
		Commit: commit,
	}
	if !full {
		return v
	}
	if commit != "" {
		v.Latest, _ = g.Log(commit, 1)
		v.Count, _ = w.countCommits(g, commit)
		v.Tree, v.TreeTruncated = buildFileTree(g, commit, active)
	}
	// Tags share the ref picker's target: a tag names a commit, so browsing a
	// tag is the same page as browsing a branch. One listing answers both pickers;
	// branches stay alphabetical and tags stay newest first.
	refs, _ := g.Refs("refs/heads/", "refs/tags/")
	var tags []git.RefEntry
	for _, rf := range refs {
		switch {
		case strings.HasPrefix(rf.Name, "refs/heads/"):
			name := strings.TrimPrefix(rf.Name, "refs/heads/")
			// The artifacts branch is a store, not source history.
			if images.IsBranch(name) {
				continue
			}
			v.Branches = append(v.Branches, name)
			if name == ref {
				v.OnBranch = true
			}
		case strings.HasPrefix(rf.Name, "refs/tags/"):
			tags = append(tags, rf)
			if strings.TrimPrefix(rf.Name, "refs/tags/") == ref {
				v.OnTag = true
			}
		}
	}
	sort.Strings(v.Branches)
	sort.SliceStable(tags, func(i, j int) bool {
		if tags[i].When != tags[j].When {
			return tags[i].When > tags[j].When
		}
		return tags[i].Name < tags[j].Name
	})
	v.Tags = make([]string, 0, len(tags))
	for _, tag := range tags {
		v.Tags = append(v.Tags, strings.TrimPrefix(tag.Name, "refs/tags/"))
	}
	return v
}

func (w *Web) Tree(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	ref, p := r.PathValue("ref"), r.PathValue("path")
	if !safePath(p) {
		http.Error(rw, "invalid path", http.StatusBadRequest)
		return
	}
	g := m.Git()
	commit, _ := g.RevParse(ref)
	if commit == "" {
		w.notFound(rw, r)
		return
	}
	treeish := commit
	if p != "" {
		treeish = commit + ":" + p
	}
	entries, err := g.LsTree(treeish)
	if err != nil {
		http.Error(rw, "not a directory", http.StatusBadRequest)
		return
	}
	sortEntries(entries)
	full := !htmxRequest(r)
	view := w.codeShell(r, m, ref, commit, p, full)
	view.Mode = "tree"
	view.Path = p
	view.Parent = parentPath(p)
	view.Entries = entries
	view.Crumbs = crumbs(p)
	if !full {
		w.render(rw, "code_main", view, 0)
		return
	}
	view.Page = w.page(r, m.Name+" · "+ref)
	w.render(rw, "code", view, 0)
}

func (w *Web) Blob(rw http.ResponseWriter, r *http.Request) { w.blob(rw, r, false) }

func (w *Web) Raw(rw http.ResponseWriter, r *http.Request) { w.blob(rw, r, true) }

func (w *Web) blob(rw http.ResponseWriter, r *http.Request, raw bool) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	ref, p := r.PathValue("ref"), r.PathValue("path")
	if !safePath(p) {
		http.Error(rw, "invalid path", http.StatusBadRequest)
		return
	}
	g := m.Git()
	commit, _ := g.RevParse(ref)
	if commit == "" {
		w.notFound(rw, r)
		return
	}
	stream, err := g.OpenBlobAt(commit, p)
	if err != nil {
		w.notFound(rw, r)
		return
	}
	defer stream.Close()

	// A file tracked by Git LFS is a pointer in the tree. Resolving it here is
	// what makes both the download and the preview show the asset instead of the
	// stub that stands in for it.
	src, err := w.openBlobSource(m, stream)
	if err != nil {
		w.serverError(rw, r, "cannot read "+p+": "+err.Error())
		return
	}
	if src.object != nil {
		defer src.object.Close()
	}

	if raw {
		if src.object != nil {
			// ServeContent gives a large asset Range, HEAD and conditional
			// requests without this path buffering it. The object id is its
			// content, so it is the right validator and cannot go stale.
			h := rw.Header()
			h.Set("Content-Type", rawContentType(p))
			h.Set("X-Content-Type-Options", "nosniff")
			if isSVG(p) {
				h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
			}
			h.Set("Cache-Control", w.downloadCacheControl(m)+", no-transform")
			h.Set("ETag", `"`+src.oid+`"`)
			http.ServeContent(rw, r, p, time.Time{}, src.object)
			return
		}
		if src.missing {
			http.Error(rw, "vole: the LFS object this file names is not stored on this instance",
				http.StatusNotFound)
			return
		}
		// The download is the one place that should carry every byte, so it is
		// streamed rather than read and written: a 100 MiB asset costs one copy
		// buffer per request, not 100 MiB of heap. A byte range skips the bytes
		// before it in the stream (git cannot seek) and copies only the requested
		// part, so the win is what does not cross the network.
		h := rw.Header()
		// An image is served as its type so an <img> in a README and the source
		// view's preview both work. Everything else stays text/plain, and nosniff
		// keeps a blob that contains HTML from being treated as a document on this
		// origin.
		h.Set("Content-Type", rawContentType(p))
		h.Set("X-Content-Type-Options", "nosniff")
		if isSVG(p) {
			// An SVG opened directly is a document, and a document can carry
			// script. The policy makes it inert; as an <img> it renders normally.
			h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
		}
		// The announced length is part of the contract, so a text blob must not be
		// re-encoded on the way out; a compressed body has no such length.
		h.Set("Cache-Control", w.downloadCacheControl(m)+", no-transform")
		h.Set("Accept-Ranges", "bytes")
		// openBlobSource consumed the head to look for a pointer; put it back in
		// front of the rest of the git stream.
		body := io.MultiReader(bytes.NewReader(src.head), stream)
		size := stream.Size
		br, partial, unsatisfiable := parseByteRange(r.Header.Get("Range"), size)
		if unsatisfiable {
			h.Set("Content-Range", fmt.Sprintf("bytes */%d", size))
			rw.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		if partial {
			h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", br.start, br.start+br.length-1, size))
			h.Set("Content-Length", strconv.FormatInt(br.length, 10))
			rw.WriteHeader(http.StatusPartialContent)
			if r.Method == http.MethodHead {
				return
			}
			if br.start > 0 {
				if _, err := io.CopyN(io.Discard, body, br.start); err != nil {
					w.Logger("raw %s %s: skip: %v", m.Name, p, err)
					return
				}
			}
			if _, err := io.CopyN(rw, body, br.length); err != nil {
				// The client hung up mid-download; headers are already out.
				w.Logger("raw %s %s: %v", m.Name, p, err)
			}
			return
		}
		h.Set("Content-Length", strconv.FormatInt(size, 10))
		if r.Method == http.MethodHead {
			return
		}
		if _, err := io.Copy(rw, body); err != nil {
			// The client hung up mid-download; headers are already out.
			w.Logger("raw %s %s: %v", m.Name, p, err)
		}
		return
	}
	// Everything the page shows is a preview: the tree and the line numbers are
	// bounded, so there is no reason to hold the whole file.
	var (
		data      []byte
		truncated bool
		size      int64
	)
	switch {
	case src.object != nil:
		size = src.size
		n := size
		if n > maxInlineBytes {
			n = maxInlineBytes
			truncated = true
		}
		data = make([]byte, n)
		if _, err := io.ReadFull(src.object, data); err != nil {
			w.serverError(rw, r, "cannot read "+p+": "+err.Error())
			return
		}
	case src.missing:
		// Show what is committed, but say plainly that it is not the file.
		data, size = src.head, stream.Size
	default:
		rest, restTruncated, err := stream.ReadPrefix(int64(maxInlineBytes - len(src.head)))
		if err != nil {
			w.serverError(rw, r, "cannot read "+p+": "+err.Error())
			return
		}
		data = append(src.head, rest...)
		truncated = restTruncated
		size = stream.Size
	}
	content := string(data)
	image := isImage(p)
	// A raster format can start with bytes that happen to be valid UTF-8 (a GIF
	// begins "GIF89a"), so validity is not what decides whether a picture has a
	// source to read. An image that is not an SVG is binary by definition.
	raster := image && !isSVG(p)
	binary := !utf8.Valid(data) || raster
	// A table row per line is pleasant to read and cheap for a source file, but a
	// million blank lines would be neither. Past the cap the page falls back to a
	// preformatted block.
	const maxNumberedLines = 5000
	lines := strings.Split(content, "\n")
	lineCut := false
	if len(lines) > maxNumberedLines {
		lines = lines[:maxNumberedLines]
		lineCut = true
	}
	// The browser colours the same bytes the table shows. All the server does is
	// name the language, and a language it cannot name stays plain, which is
	// better than guessing wrong about its grammar.
	language := ""
	if !binary {
		language = prismLanguage(p)
	}
	markdown := !binary && isMarkdown(p)
	model := isModel(p)
	// A markdown file opens as source like any other file. Rendering it is an
	// explicit choice, so the code browser never hides the bytes by default. A
	// raster image or a binary model has no source worth reading, so the picture
	// or the mesh is the file; an SVG, an OBJ, a glTF or an ASCII STL is text and
	// keeps its source view until preview is asked for. A file past the preview
	// cap stays a download.
	preview := false
	switch {
	case markdown:
		preview = !truncated && r.URL.Query().Get("preview") == "1"
	case model && binary:
		preview = size > 0 && size <= maxModelPreviewBytes
	case model:
		preview = size > 0 && !truncated && r.URL.Query().Get("preview") == "1"
	case image && binary:
		preview = size > 0 && size <= maxMediaPreviewBytes
	case image:
		preview = size > 0 && !truncated && r.URL.Query().Get("preview") == "1"
	}
	var rendered template.HTML
	if preview && markdown {
		// The document knows where it lives, so a relative link in it can be
		// resolved against its directory instead of the URL it is being read at.
		rendered = w.renderTreeMarkdown(treeDoc{Repo: m.Name, Ref: ref, Path: p}, content)
	}
	full := !htmxRequest(r)
	view := w.codeShell(r, m, ref, commit, p, full)
	view.Mode = "blob"
	view.Path = p
	view.Parent = parentPath(p)
	view.Crumbs = crumbs(p)
	view.Content = content
	view.Markdown = rendered
	view.Binary = binary
	view.Truncated = truncated
	view.LineCut = lineCut
	view.Lines = lines
	view.Language = language
	view.Size = size
	view.LFSMissing = src.missing
	view.IsMarkdown = markdown
	view.IsImage = image
	view.ImagePreview = image && preview
	view.IsModel = model
	if model {
		view.ModelFormat = modelFormat(p)
	}
	view.ModelPreview = model && preview
	view.Preview = preview
	if !full {
		w.render(rw, "code_main", view, 0)
		return
	}
	view.Page = w.page(r, m.Name+" · "+p)
	w.render(rw, "code", view, 0)
}

// blobSource is what a blob turned out to be: a pointer whose object this
// repository may serve, a pointer whose object is missing, or an ordinary file
// whose head has been read and must be put back in front of the stream.
type blobSource struct {
	head    []byte
	object  *os.File
	size    int64
	oid     string
	missing bool
}

// openBlobSource reads at most one pointer's worth of the blob. A regular file
// is left for the caller to continue reading; a pointer is resolved through the
// repository's LFS namespace, so a private repository and another repository's
// object answer the same 404 they would anywhere else.
func (w *Web) openBlobSource(m *repo.Meta, stream *git.BlobStream) (blobSource, error) {
	var src blobSource
	head, truncated, err := stream.ReadPrefix(lfs.MaxPointerBytes)
	if err != nil {
		return src, err
	}
	src.head = head
	// A pointer is small by definition; a larger blob that begins with the same
	// version line is a real file.
	if truncated || stream.Size > lfs.MaxPointerBytes {
		return src, nil
	}
	ptr, ok := lfs.ParsePointer(head)
	if !ok {
		return src, nil
	}
	if w.LFS == nil {
		src.missing = true
		return src, nil
	}
	f, n, err := w.LFS.Open(m.Name, ptr.OID)
	if err != nil {
		src.missing = true
		w.Logger("lfs open %s %s: %v", m.Name, ptr.OID, err)
		return src, nil
	}
	if n != ptr.Size {
		f.Close()
		src.missing = true
		w.Logger("lfs size %s %s: stored %d, pointer says %d", m.Name, ptr.OID, n, ptr.Size)
		return src, nil
	}
	src.object, src.size, src.oid = f, n, ptr.OID
	return src, nil
}

func (w *Web) Commits(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	ref := r.PathValue("ref")
	release, ok := w.gitSlot(rw, r)
	if !ok {
		return
	}
	defer release()
	g, cancel := gitRepo(r, m)
	defer cancel()
	commit, _ := g.RevParse(ref)
	if commit == "" {
		w.notFound(rw, r)
		return
	}
	commits, err := g.Log(commit, 100)
	if err != nil {
		w.serverError(rw, r, "cannot read commit history: "+err.Error())
		return
	}
	w.render(rw, "commits", struct {
		Page
		Name    string
		Ref     string
		Commits []git.Commit
	}{w.page(r, m.Name+" · history"), m.Name, ref, commits}, 0)
}

// cloneBase is the read-only HTTP transport root this instance advertises. It is
// what a visitor who wants to clone without an account is shown.
//
// The configured public_url wins whenever it is set: a download or clone URL that
// follows the request's Host header is a URL an attacker can choose, and the
// browser is not the only consumer — a copied clone URL ends up in somebody's
// terminal. Without a public_url the origin the browser used is the only
// information available, and forwarded headers are honoured only when the instance
// declares a trusted proxy.
func (w *Web) cloneBase(r *http.Request) string {
	return w.canonicalBase(r) + "/"
}

func (w *Web) cloneURL(r *http.Request, name string) string {
	return w.cloneBase(r) + name + ".git"
}

// canonicalBase is the origin generated links use, without a trailing slash.
func (w *Web) canonicalBase(r *http.Request) string {
	if w.Cfg != nil {
		if base := w.Cfg.BaseURL(); base != "" {
			return base
		}
	}
	return requestOrigin(r, w.trustsProxy())
}

// requestOrigin reconstructs the origin a request reached, using the forwarding
// header only when the operator has declared a trusted proxy. A proxy that does not
// set it is not evidence for anything, and a client that sets it must not be
// believed.
func requestOrigin(r *http.Request, trustForwarded bool) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if trustForwarded {
		if p := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto"))); p == "https" || p == "http" {
			scheme = p
		}
	}
	return scheme + "://" + r.Host
}

// trustsProxy reports whether the instance is configured to believe forwarded
// headers. The client-address header is the instance's statement that something in
// front of it rewrites them.
func (w *Web) trustsProxy() bool {
	return w.Cfg != nil && strings.TrimSpace(w.Cfg.GitHTTPClientIPHeader) != ""
}

// siteURL is where a repository's site is served. A forge that is reached over
// HTTPS links to its sites over HTTPS: a link that downgrades the scheme is a
// mixed-content warning at best and a broken site at worst.
func (w *Web) siteURL(r *http.Request, name string) string {
	if w.Cfg == nil || w.Cfg.PagesDomain == "" {
		return ""
	}
	scheme := "http"
	if base := w.canonicalBase(r); strings.HasPrefix(base, "https://") {
		scheme = "https"
	}
	return scheme + "://" + name + "." + w.Cfg.PagesDomain
}

// sshURL is the SSH transport the repository header offers. The host is the
// instance's configured name, from public_url, when there is one: ssh_addr is
// the address the SSH listener binds, and a bind address such as 0.0.0.0 is not
// something a person can connect to. The port always comes from ssh_addr,
// because that is the port the listener answers on. Without a public_url there
// is no configured name, so the listener's own address is all there is.
func (w *Web) sshURL(name string) string {
	host, port, user := "", "", "git"
	if w.Cfg != nil {
		host, port = splitSSHAddr(w.Cfg.SSHAddr)
		if w.Cfg.SSHUser != "" {
			user = w.Cfg.SSHUser
		}
		if u, err := config.ParsePublicURL(w.Cfg.PublicURL); err == nil && u != nil {
			host = u.Hostname()
		}
	}
	return fmt.Sprintf("ssh://%s@%s/%s.git", user, netJoin(host, port), name)
}

// splitSSHAddr separates a listen address into the host and the port, tolerating
// a bare address with no port the way config validation does. An IPv6 host is
// returned bare; netJoin puts the brackets back.
func splitSSHAddr(addr string) (host, port string) {
	if h, p, err := net.SplitHostPort(addr); err == nil {
		return h, p
	}
	return addr, ""
}

func netJoin(host, port string) string {
	if port == "" || port == "22" {
		if strings.Contains(host, ":") {
			return "[" + host + "]"
		}
		return host
	}
	return net.JoinHostPort(host, port)
}
