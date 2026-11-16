package web

// Attaching release artifacts from the browser.
//
// The CLI uploads the bytes over SSH and then pushes the pointers, and this is
// the same order with the web's own hands: bytes into the object store first,
// pointers on the metadata branch second. A published download therefore never
// names bytes that were never stored, and a failed upload publishes nothing. The
// two writers share the store, the pointer format, and the metadata function, so
// a file attached here is indistinguishable from one attached by
// `vole release attach` — including for `git clone` of the metadata branch,
// which carries both.
//
// A multipart body is read as a stream, not as form values: a directory upload
// carries its paths in each part's Content-Disposition filename, and
// r.ParseForm/ParseMultipartForm both flatten that to a base name. The CSRF field
// is checked after the parts are on disk and before anything is stored, which is
// the earliest point that does not require buffering the body in memory.

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"rodent.software/vole/core/git"
	"rodent.software/vole/internal/format"
	"rodent.software/vole/metadata"
)

// maxAttachParts bounds how many files one form may carry. A release is a
// download page, not a build cache: a hundred files is already a package tree,
// and a bound is what keeps one request from spending an afternoon in the
// metadata writer.
const maxAttachParts = 100

// maxAttachField bounds the small text fields beside the files (the CSRF token
// and the path prefix).
const maxAttachField = 4 << 10

// attachLimit is the most one upload request may carry. It is the object store's
// per-object cap when the instance sets one, because a request is a handful of
// files and no single file may exceed it anyway; without a configured cap, four
// times the per-object default is still a release artifact and not a backup.
func (w *Web) attachLimit() int64 {
	if w.LFS != nil && w.LFS.MaxBytes > 0 {
		return w.LFS.MaxBytes
	}
	return 1 << 30
}

// upload is one file read off the request, waiting to be stored.
type upload struct {
	// name is the path the browser sent, before the prefix is applied.
	name string
	// temp is the spool file holding the bytes until the store takes them.
	temp string
	// target is the artifact path once the prefix is known.
	target string
	oid    string
	size   int64
}

// AttachRelease is POST /<name>/releases/<tag>/attach.
func (w *Web) AttachRelease(rw http.ResponseWriter, r *http.Request) {
	tag := r.PathValue("tag")
	ctx, ok := w.beginMultipartWrite(rw, r, w.attachLimit())
	if !ok {
		return
	}
	if !canMaintain(ctx.ACL, ctx.Name) {
		w.notFound(rw, r)
		return
	}
	if w.LFS == nil {
		w.serverError(rw, r, "this instance has no object store, so an artifact cannot be stored")
		return
	}
	m := ctx.Repo
	g := m.Git()
	t, err := g.Tag(tag)
	if err != nil {
		w.notFound(rw, r)
		return
	}
	if !t.Annotated {
		w.fail(rw, r, http.StatusBadRequest,
			"A lightweight tag cannot carry attached files; annotate it first (`git tag -a`).", nil)
		return
	}
	// The same rule the edit form applies, enforced here as well: a channel owns
	// the URL, so the release it names does not change until the channel moves.
	if msg := w.releaseRefusal(m, t); msg != "" {
		w.fail(rw, r, http.StatusConflict, msg, nil)
		return
	}

	// A cross-origin form post is refused before the body is read: the token check
	// needs the body, but a request the browser already says came from somewhere
	// else should not be allowed to spend the instance's disk first.
	if !w.sameOriginRequest(r) {
		w.fail(rw, r, http.StatusForbidden, "bad request", nil)
		return
	}
	parts, prefix, csrf, ok := w.readAttachParts(rw, r)
	if !ok {
		return
	}
	defer func() {
		for _, u := range parts {
			os.Remove(u.temp)
		}
	}()
	if len(parts) == 0 {
		w.fail(rw, r, http.StatusBadRequest, "Choose at least one file to attach.", nil)
		return
	}
	// The token arrives inside the body, so it is checked once the body has been
	// read and before the first byte reaches the store.
	if !w.csrfToken(r, csrf) {
		w.fail(rw, r, http.StatusForbidden, "bad request", nil)
		return
	}

	arts, err := w.prepareAttach(g, tag, prefix, parts)
	if err != nil {
		w.fail(rw, r, http.StatusBadRequest, err.Error(), nil)
		return
	}
	if err := w.reserveAttachBytes(m.Name, parts); err != nil {
		w.fail(rw, r, http.StatusRequestEntityTooLarge, err.Error(), nil)
		return
	}
	for i := range parts {
		if err := w.storeAttach(m.Name, parts[i], arts[i]); err != nil {
			w.serverError(rw, r, "cannot store "+arts[i].Name+": "+err.Error())
			return
		}
	}

	// Channels can move while the body is being read, so the rule is asked again
	// where it matters: immediately before the pointers are published.
	if msg := w.releaseRefusal(m, t); msg != "" {
		w.fail(rw, r, http.StatusConflict, msg, nil)
		return
	}

	message := fmt.Sprintf("release: %s artifacts (web)", tag)
	if err := metadata.WriteReleasePointers(g, metadata.Ref, tag, arts, message, ctx.Name); err != nil {
		w.serverError(rw, r, "cannot write the artifact pointers: "+err.Error())
		return
	}
	w.audit("web.release.attach", ctx.Name, m.Name, fmt.Sprintf("%s: %d file(s)", tag, len(arts)))
	w.refreshReleaseEvents(m)
	http.Redirect(rw, r, "/"+m.Name+"/releases/"+pathURL(tag), http.StatusSeeOther)
}

// readAttachParts spools every file in the body to a temporary file, hashing it
// as it arrives. Nothing is stored or published here: a refusal at any later step
// costs the upload and nothing else.
func (w *Web) readAttachParts(rw http.ResponseWriter, r *http.Request) (parts []upload, prefix, csrf string, ok bool) {
	mr, err := r.MultipartReader()
	if err != nil {
		w.fail(rw, r, http.StatusBadRequest, "This form must be submitted as a file upload.", nil)
		return nil, "", "", false
	}
	cleanup := func() {
		for _, u := range parts {
			os.Remove(u.temp)
		}
	}
	for {
		p, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			cleanup()
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				w.fail(rw, r, http.StatusRequestEntityTooLarge,
					fmt.Sprintf("The upload is larger than %d bytes; attach the files with `vole release attach`.", tooLarge.Limit), nil)
			} else {
				w.fail(rw, r, http.StatusBadRequest, "cannot read the upload: "+err.Error(), nil)
			}
			return nil, "", "", false
		}
		switch p.FormName() {
		case "csrf":
			csrf = readAttachField(p)
		case "path":
			prefix = readAttachField(p)
		case "files":
			name := attachPartName(p)
			if name == "" {
				p.Close()
				continue // an empty file input sends one part with no filename
			}
			if len(parts) >= maxAttachParts {
				p.Close()
				cleanup()
				w.fail(rw, r, http.StatusBadRequest,
					fmt.Sprintf("A browser upload is limited to %d files; use `vole release attach` for a directory.", maxAttachParts), nil)
				return nil, "", "", false
			}
			u, err := w.spoolAttach(p)
			p.Close()
			if err != nil {
				cleanup()
				var tooLarge *lfsTooLarge
				if errors.As(err, &tooLarge) {
					w.fail(rw, r, http.StatusRequestEntityTooLarge,
						fmt.Sprintf("%s is larger than the %d-byte object limit; use `vole release attach`.", name, tooLarge.limit), nil)
				} else {
					w.fail(rw, r, http.StatusInternalServerError, "cannot buffer the upload: "+err.Error(), nil)
				}
				return nil, "", "", false
			}
			u.name = name
			parts = append(parts, u)
		default:
			// A field the form does not have is ignored: a proxy or a future
			// control adding one should not turn an upload into a 400.
		}
		p.Close()
	}
	return parts, prefix, csrf, true
}

// readAttachField reads a small text part without letting a client decide how
// much of it the server keeps.
func readAttachField(p *multipart.Part) string {
	b, _ := io.ReadAll(io.LimitReader(p, maxAttachField))
	return strings.TrimSpace(string(b))
}

// attachPartName is the path a browser sent for one file. Part.FileName() cannot
// be used: it applies filepath.Base, which is exactly the directory information a
// folder upload needs to keep.
func attachPartName(p *multipart.Part) string {
	_, params, err := mime.ParseMediaType(p.Header.Get("Content-Disposition"))
	if err != nil {
		return ""
	}
	return params["filename"]
}

// lfsTooLarge is a per-file refusal raised while spooling.
type lfsTooLarge struct{ limit int64 }

func (e *lfsTooLarge) Error() string {
	return fmt.Sprintf("file is larger than %d bytes", e.limit)
}

// spoolAttach copies one part to a temporary file while hashing it, which is the
// only way to learn the object id the store needs without holding the file in
// memory or reading it twice.
func (w *Web) spoolAttach(p io.Reader) (upload, error) {
	dir := filepath.Join(w.LFS.Root, "tmp")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return upload{}, err
	}
	f, err := os.CreateTemp(dir, "attach-*")
	if err != nil {
		return upload{}, err
	}
	limit := w.attachLimit()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(p, limit+1))
	closeErr := f.Close()
	switch {
	case err != nil:
		return upload{temp: f.Name()}, err
	case closeErr != nil:
		return upload{temp: f.Name()}, closeErr
	case n > limit:
		return upload{temp: f.Name()}, &lfsTooLarge{limit: limit}
	}
	return upload{temp: f.Name(), oid: hex.EncodeToString(h.Sum(nil)), size: n}, nil
}

// prepareAttach turns the browser's paths into artifact paths, refuses the shapes
// a tree cannot hold, and says what would be replaced. The artifacts it returns
// are in the same order as parts.
func (w *Web) prepareAttach(g *git.Repo, tag, prefix string, parts []upload) ([]metadata.Artifact, error) {
	prefix = strings.Trim(strings.TrimSpace(prefix), "/")
	if prefix != "" {
		if err := metadata.ValidArtifactPath(prefix); err != nil {
			return nil, fmt.Errorf("path %q: %w", prefix, err)
		}
	}
	seen := make(map[string]string, len(parts))
	for i := range parts {
		rel := parts[i].name
		for strings.HasPrefix(rel, "./") {
			rel = strings.TrimPrefix(rel, "./")
		}
		rel = strings.TrimPrefix(rel, "/")
		target := rel
		if prefix != "" {
			target = prefix + "/" + rel
		}
		if err := metadata.ValidArtifactPath(target); err != nil {
			return nil, fmt.Errorf("%s: %w", target, err)
		}
		if _, dup := seen[target]; dup {
			return nil, fmt.Errorf("two files would be attached as %q; rename one", target)
		}
		seen[target] = parts[i].temp
		parts[i].target = target
	}

	existing, err := metadata.ListReleaseArtifacts(g, tag)
	if err != nil {
		return nil, fmt.Errorf("cannot read the attached files: %w", err)
	}
	for _, e := range existing {
		for _, u := range parts {
			if u.target == e.Name {
				continue // a replacement of one path is an edit, not a conflict
			}
			if strings.HasPrefix(u.target, e.Name+"/") {
				return nil, fmt.Errorf("%s is a file on this release, so %s cannot be attached under it", e.Name, u.target)
			}
			if strings.HasPrefix(e.Name, u.target+"/") {
				return nil, fmt.Errorf("%s is a directory on this release, so a file cannot be attached as %s", e.Name, u.target)
			}
		}
	}

	arts := make([]metadata.Artifact, len(parts))
	for i := range parts {
		arts[i] = metadata.Artifact{Name: parts[i].target, OID: parts[i].oid, Size: parts[i].size}
	}
	return arts, nil
}

// reserveAttachBytes refuses an upload that would take the repository past its
// object-store quota. It runs before the first byte is stored, so a refusal
// leaves the store exactly as it was. Bytes already linked to this repository
// cost nothing: the store is content-addressed and shared.
func (w *Web) reserveAttachBytes(repo string, parts []upload) error {
	if w.Cfg == nil || w.Cfg.RepoMaxLFSBytes <= 0 {
		return nil
	}
	var used int64
	if err := w.LFS.RepoWalk(repo, func(_ string, size int64) error {
		used += size
		return nil
	}); err != nil {
		return fmt.Errorf("cannot measure the object store to check its quota: %w", err)
	}
	var add int64
	for _, u := range parts {
		if !w.LFS.Has(repo, u.oid) {
			add += u.size
		}
	}
	if used+add > w.Cfg.RepoMaxLFSBytes {
		return fmt.Errorf("this repository's files take %s and this upload adds %s, over the %s limit; raise repo_max_lfs_bytes, remove a release, or attach with the CLI",
			format.Bytes(used), format.Bytes(add), format.Bytes(w.Cfg.RepoMaxLFSBytes))
	}
	return nil
}

// storeAttach copies one spooled file into the store. The store re-hashes as it
// copies, so a spool file that changed after it was measured fails here rather
// than publishing a wrong checksum.
func (w *Web) storeAttach(repo string, u upload, art metadata.Artifact) error {
	f, err := os.Open(u.temp)
	if err != nil {
		return err
	}
	defer f.Close()
	_, _, err = w.LFS.Put(repo, art.OID, art.Size, f)
	return err
}
