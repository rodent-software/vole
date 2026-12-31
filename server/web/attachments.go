package web

import (
	"errors"
	"fmt"
	"mime"
	"net/http"
	"os"
	"path"
	"strings"
	"time"

	"rodent.software/vole/forge/repo"
	"rodent.software/vole/metadata"
)

// attachmentView is one downloadable attachment as a template needs it.
type attachmentView struct {
	metadata.Attachment
	URL string
	// Image marks attachments the browser may render inline, so the card can
	// show a thumbnail instead of only a file row.
	Image bool
}

func issueAttachmentBase(repoName, issueID string) string {
	return "/" + repoName + "/issues/" + issueID + "/attachments"
}

func issueCommentAttachmentBase(repoName, issueID, commentID string) string {
	return "/" + repoName + "/issues/" + issueID + "/comments/" + commentID + "/attachments"
}

func requestAttachmentBase(repoName, requestID string) string {
	return "/" + repoName + "/changes/" + requestID + "/attachments"
}

func requestCommentAttachmentBase(repoName, requestID, commentID string) string {
	return "/" + repoName + "/changes/" + requestID + "/comments/" + commentID + "/attachments"
}

func attachmentViews(list []metadata.Attachment, base string) []attachmentView {
	if len(list) == 0 {
		return nil
	}
	out := make([]attachmentView, 0, len(list))
	for _, a := range list {
		parts := strings.Split(a.Name, "/")
		for i := range parts {
			parts[i] = pathURL(parts[i])
		}
		_, inline := attachmentContentType(a.Name)
		out = append(out, attachmentView{
			Attachment: a,
			URL:        base + "/" + strings.Join(parts, "/"),
			Image:      inline,
		})
	}
	return out
}

// enrichIssueAttachments adds attachment metadata that the index does not store
// to an issue read from the index. It reads just this issue's directory, so a
// detail page does not pay for the whole tree.
func (w *Web) enrichIssueAttachments(m *repo.Meta, iss *metadata.Issue) {
	if iss == nil {
		return
	}
	full, found, err := metadata.LoadIssueAt(m.Git(), metadata.Ref, iss.ID)
	if err != nil || !found || full == nil {
		return
	}
	iss.Attachments = full.Attachments
	byID := make(map[string][]metadata.Attachment, len(full.Comments))
	for _, c := range full.Comments {
		byID[c.ID] = c.Attachments
	}
	for i := range iss.Comments {
		iss.Comments[i].Attachments = byID[iss.Comments[i].ID]
	}
}

// enrichRequestAttachments is enrichIssueAttachments for a change request.
func (w *Web) enrichRequestAttachments(m *repo.Meta, req *metadata.Request) {
	if req == nil {
		return
	}
	full, found, err := metadata.LoadRequestAt(m.Git(), metadata.Ref, req.ID)
	if err != nil || !found || full == nil {
		return
	}
	req.Attachments = full.Attachments
	byID := make(map[string][]metadata.Attachment, len(full.Comments))
	for _, c := range full.Comments {
		byID[c.ID] = c.Attachments
	}
	for _, rv := range full.Reviews {
		for _, c := range rv.Comments {
			byID[c.ID] = c.Attachments
		}
	}
	for i := range req.Comments {
		req.Comments[i].Attachments = byID[req.Comments[i].ID]
	}
	for ri := range req.Reviews {
		for ci := range req.Reviews[ri].Comments {
			req.Reviews[ri].Comments[ci].Attachments = byID[req.Reviews[ri].Comments[ci].ID]
		}
	}
}

// readUploadedAttachments reads the optional `attachments` file input from a
// multipart issue, comment, or change form. Nothing is stored until every file
// has passed validation and the repository quota check.
func (w *Web) readUploadedAttachments(r *http.Request, m *repo.Meta) ([]metadata.Attachment, error) {
	if r.MultipartForm == nil {
		return nil, nil
	}
	headers := r.MultipartForm.File["attachments"]
	if len(headers) == 0 {
		return nil, nil
	}
	if len(headers) > maxAttachParts {
		return nil, fmt.Errorf("attach at most %d files at a time", maxAttachParts)
	}
	if w.LFS == nil {
		return nil, fmt.Errorf("this instance has no object store, so an attachment cannot be stored")
	}
	var parts []upload
	defer func() {
		for _, u := range parts {
			os.Remove(u.temp)
		}
	}()
	seen := map[string]bool{}
	for _, fh := range headers {
		name := strings.TrimSpace(path.Base(strings.ReplaceAll(fh.Filename, "\\", "/")))
		if name == "" || name == "." || name == "/" {
			continue
		}
		if err := metadata.ValidArtifactPath(name); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if seen[name] {
			return nil, fmt.Errorf("two files are named %q; rename one", name)
		}
		seen[name] = true
		f, err := fh.Open()
		if err != nil {
			return nil, fmt.Errorf("cannot read %s: %w", name, err)
		}
		u, err := w.spoolAttach(f)
		f.Close()
		if err != nil {
			var tooLarge *lfsTooLarge
			if errors.As(err, &tooLarge) {
				return nil, fmt.Errorf("%s is larger than the %d-byte object limit", name, tooLarge.limit)
			}
			return nil, fmt.Errorf("cannot buffer %s: %w", name, err)
		}
		u.name = name
		parts = append(parts, u)
	}
	if len(parts) == 0 {
		return nil, nil
	}
	if err := w.reserveAttachBytes(m.Name, parts); err != nil {
		return nil, err
	}
	arts := make([]metadata.Attachment, 0, len(parts))
	for i := range parts {
		arts = append(arts, metadata.Attachment{Name: parts[i].name, OID: parts[i].oid, Size: parts[i].size})
		if err := w.storeAttach(m.Name, parts[i], metadata.Artifact{Name: parts[i].name, OID: parts[i].oid, Size: parts[i].size}); err != nil {
			return nil, fmt.Errorf("cannot store %s: %w", parts[i].name, err)
		}
	}
	if r.MultipartForm != nil {
		_ = r.MultipartForm.RemoveAll()
	}
	return arts, nil
}

// IssueAttachment serves an issue or issue-comment attachment.
func (w *Web) IssueAttachment(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	commentID := r.PathValue("comment")
	if !validID(id) || (commentID != "" && !validID(commentID)) {
		w.notFound(rw, r)
		return
	}
	name := r.PathValue("path")
	if err := metadata.ValidArtifactPath(name); err != nil {
		w.notFound(rw, r)
		return
	}
	iss, found, err := metadata.LoadIssueAt(m.Git(), metadata.Ref, id)
	if err != nil || !found || iss == nil {
		w.notFound(rw, r)
		return
	}
	var list []metadata.Attachment
	if commentID == "" {
		list = iss.Attachments
	} else {
		for _, c := range iss.Comments {
			if c.ID == commentID {
				list = c.Attachments
				break
			}
		}
	}
	w.serveAttachment(rw, r, m, list, name)
}

// RequestAttachment serves a change-request or request-comment attachment.
func (w *Web) RequestAttachment(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	commentID := r.PathValue("comment")
	if !validID(id) || (commentID != "" && !validID(commentID)) {
		w.notFound(rw, r)
		return
	}
	name := r.PathValue("path")
	if err := metadata.ValidArtifactPath(name); err != nil {
		w.notFound(rw, r)
		return
	}
	req, found, err := metadata.LoadRequestAt(m.Git(), metadata.Ref, id)
	if err != nil || !found || req == nil {
		w.notFound(rw, r)
		return
	}
	var list []metadata.Attachment
	if commentID == "" {
		list = req.Attachments
	} else {
		found := false
		for _, c := range req.Comments {
			if c.ID == commentID {
				list, found = c.Attachments, true
				break
			}
		}
		if !found {
			for _, rv := range req.Reviews {
				for _, c := range rv.Comments {
					if c.ID == commentID {
						list = c.Attachments
						break
					}
				}
			}
		}
	}
	w.serveAttachment(rw, r, m, list, name)
}

func (w *Web) serveAttachment(rw http.ResponseWriter, r *http.Request, m *repo.Meta, list []metadata.Attachment, name string) {
	w.serveAttachmentCached(rw, r, m, list, name, w.downloadCacheControl(m))
}

func (w *Web) serveAttachmentCached(rw http.ResponseWriter, r *http.Request, m *repo.Meta, list []metadata.Attachment, name, cacheControl string) {
	var att *metadata.Attachment
	for i := range list {
		if list[i].Name == name {
			att = &list[i]
			break
		}
	}
	if att == nil || w.LFS == nil {
		w.notFound(rw, r)
		return
	}
	f, _, err := w.LFS.Open(m.Name, att.OID)
	if err != nil {
		if w.Logger != nil {
			w.Logger("attachment %s/%s: %v", m.Name, name, err)
		}
		w.notFound(rw, r)
		return
	}
	defer f.Close()
	ctype, inline := attachmentContentType(name)
	rw.Header().Set("ETag", `"`+att.OID+`"`)
	rw.Header().Set("Content-Type", ctype)
	rw.Header().Set("X-Content-Type-Options", "nosniff")
	if inline {
		rw.Header().Set("Content-Disposition", fmt.Sprintf("inline; filename=%q", releaseSafe(path.Base(name))))
	} else {
		rw.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", releaseSafe(path.Base(name))))
	}
	rw.Header().Set("Cache-Control", cacheControl)
	http.ServeContent(rw, r, releaseSafe(path.Base(name)), time.Time{}, f)
}

func attachmentContentType(name string) (string, bool) {
	ext := strings.ToLower(path.Ext(name))
	switch ext {
	case ".png":
		return "image/png", true
	case ".jpg", ".jpeg":
		return "image/jpeg", true
	case ".gif":
		return "image/gif", true
	case ".webp":
		return "image/webp", true
	case ".avif":
		return "image/avif", true
	}
	if t := mime.TypeByExtension(ext); t != "" && strings.HasPrefix(t, "image/") {
		// SVG and other active image formats stay downloads.
		return "application/octet-stream", false
	}
	return artifactType(name), false
}

func validID(id string) bool {
	return len(id) == 26
}
