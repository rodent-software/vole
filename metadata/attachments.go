package metadata

// User attachments are files stored in the repository's LFS object store and
// named by standard git-lfs pointer blobs on the metadata branch. They live
// beside the issue, change request, or comment that owns them:
//
//	issues/<issue>/attachments/<path>
//	issues/<issue>/comments/<comment>/attachments/<path>
//	changes/<change>/attachments/<path>
//	changes/<change>/comments/<comment>/attachments/<path>
//
// The pointer is the whole record. That keeps gc's existing reachability rule
// (every pointer blob on a live ref is kept), pre-receive pointer hygiene, and
// `git clone` of the metadata branch working without a second manifest format.

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"rodent.software/vole/core/git"
	"rodent.software/vole/core/lfs"
	"rodent.software/vole/internal/artifactpath"
)

// Attachment is one file attached to an issue, change request, or comment.
type Attachment struct {
	Name string
	OID  string
	Size int64
}

var (
	issueAttachmentRE   = regexp.MustCompile(`^issues/([0-9A-HJKMNP-TV-Z]{26})(?:/comments/([0-9A-HJKMNP-TV-Z]{26}))?/attachments/(.+)$`)
	requestAttachmentRE = regexp.MustCompile(`^changes/([0-9A-HJKMNP-TV-Z]{26})(?:/reviews/([0-9A-HJKMNP-TV-Z]{26})/comments/([0-9A-HJKMNP-TV-Z]{26})|/comments/([0-9A-HJKMNP-TV-Z]{26}))?/attachments/(.+)$`)
)

// AttachmentPathInfo is what a metadata attachment path names.
type AttachmentPathInfo struct {
	ID        string // issue or change request id
	CommentID string // empty for the issue/change itself
	ReviewID  string // non-empty for a review-comment attachment
	Name      string // slash-separated path under attachments/
}

// ParseIssueAttachmentPath reports whether path is an issue or issue-comment
// attachment pointer.
func ParseIssueAttachmentPath(path string) (AttachmentPathInfo, bool) {
	m := issueAttachmentRE.FindStringSubmatch(path)
	if m == nil {
		return AttachmentPathInfo{}, false
	}
	return AttachmentPathInfo{ID: m[1], CommentID: m[2], Name: m[3]}, true
}

// ParseRequestAttachmentPath reports whether path is a change-request or
// request-comment attachment pointer.
func ParseRequestAttachmentPath(path string) (AttachmentPathInfo, bool) {
	m := requestAttachmentRE.FindStringSubmatch(path)
	if m == nil {
		return AttachmentPathInfo{}, false
	}
	if m[2] != "" {
		return AttachmentPathInfo{ID: m[1], ReviewID: m[2], CommentID: m[3], Name: m[5]}, true
	}
	return AttachmentPathInfo{ID: m[1], CommentID: m[4], Name: m[5]}, true
}

// IsIssueAttachmentPath reports whether path is an attachment under issues/.
func IsIssueAttachmentPath(path string) bool {
	_, ok := ParseIssueAttachmentPath(path)
	return ok
}

// IsRequestAttachmentPath reports whether path is an attachment under changes/.
func IsRequestAttachmentPath(path string) bool {
	_, ok := ParseRequestAttachmentPath(path)
	return ok
}

// IssueAttachmentPath is where one issue attachment pointer lives.
func IssueAttachmentPath(issueID, name string) string {
	return issueAttachmentPrefix(issueID, "") + name
}

// IssueCommentAttachmentPath is where one issue-comment attachment pointer lives.
func IssueCommentAttachmentPath(issueID, commentID, name string) string {
	return issueAttachmentPrefix(issueID, commentID) + name
}

// RequestAttachmentPath is where one change-request attachment pointer lives.
func RequestAttachmentPath(requestID, name string) string {
	return requestAttachmentPrefix(requestID, "", "") + name
}

// RequestCommentAttachmentPath is where one request-comment attachment pointer lives.
func RequestCommentAttachmentPath(requestID, commentID, name string) string {
	return requestAttachmentPrefix(requestID, "", commentID) + name
}

// ReviewCommentAttachmentPath is where one review-comment attachment pointer lives.
func ReviewCommentAttachmentPath(requestID, reviewID, commentID, name string) string {
	return requestAttachmentPrefix(requestID, reviewID, commentID) + name
}

func issueAttachmentPrefix(issueID, commentID string) string {
	if commentID != "" {
		return fmt.Sprintf("%s/%s/%s/%s/attachments/", IssuesDir, issueID, commentsDir, commentID)
	}
	return fmt.Sprintf("%s/%s/attachments/", IssuesDir, issueID)
}

func requestAttachmentPrefix(requestID, reviewID, commentID string) string {
	if reviewID != "" && commentID != "" {
		return fmt.Sprintf("%s/%s/%s/%s/%s/%s/attachments/", ChangesDir, requestID, reviewDir, reviewID, commentDir, commentID)
	}
	if commentID != "" {
		return fmt.Sprintf("%s/%s/%s/%s/attachments/", ChangesDir, requestID, commentDir, commentID)
	}
	return fmt.Sprintf("%s/%s/attachments/", ChangesDir, requestID)
}

func reviewCommentAttachmentPrefix(requestID, reviewID, commentID string) string {
	return requestAttachmentPrefix(requestID, reviewID, commentID)
}

// parseAttachmentPointer validates one attachment path and its pointer body.
func parseAttachmentPointer(path, name, raw string) (Attachment, string) {
	if err := artifactpath.Valid(name); err != nil {
		return Attachment{}, fmt.Sprintf("%s: %v", path, err)
	}
	p, ok := lfs.ParsePointer([]byte(raw))
	if !ok {
		return Attachment{}, fmt.Sprintf("%s: an attachment must be a git-lfs pointer; upload it with vole issue attach or vole change attach", path)
	}
	return Attachment{Name: name, OID: p.OID, Size: p.Size}, ""
}

// validateAttachments checks the attachment list a writer is about to publish.
func validateAttachments(what string, list []Attachment) error {
	seen := map[string]bool{}
	for _, a := range list {
		if err := artifactpath.Valid(a.Name); err != nil {
			return fmt.Errorf("%s attachment %q: %w", what, a.Name, err)
		}
		if !lfs.ValidOID(a.OID) {
			return fmt.Errorf("%s attachment %q has a malformed object id", what, a.Name)
		}
		if a.Size < 0 {
			return fmt.Errorf("%s attachment %q has a negative size", what, a.Name)
		}
		if seen[a.Name] {
			return fmt.Errorf("%s attachment %q appears twice", what, a.Name)
		}
		seen[a.Name] = true
	}
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	sort.Strings(names)
	for i := 1; i < len(names); i++ {
		if strings.HasPrefix(names[i], names[i-1]+"/") {
			return fmt.Errorf("%s attachments %q and %q conflict: a path cannot be a file and a directory",
				what, names[i-1], names[i])
		}
	}
	return nil
}

// normaliseAttachments copies and sorts an attachment list, refusing duplicates.
func normaliseAttachments(what string, list []Attachment) ([]Attachment, error) {
	out := append([]Attachment(nil), list...)
	if err := validateAttachments(what, out); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// writeAttachmentPointers writes pointer blobs into an open metadata tree.
func writeAttachmentPointers(files map[string][]byte, prefix string, what string, list []Attachment) error {
	norm, err := normaliseAttachments(what, list)
	if err != nil {
		return err
	}
	for _, a := range norm {
		for path := range files {
			if !strings.HasPrefix(path, prefix) {
				continue
			}
			existing := strings.TrimPrefix(path, prefix)
			if existing == a.Name {
				continue // replacing the same path is an edit
			}
			if strings.HasPrefix(a.Name, existing+"/") {
				return fmt.Errorf("%s attachment %q conflicts with %q: a path cannot be a file and a directory",
					what, a.Name, existing)
			}
			if strings.HasPrefix(existing, a.Name+"/") {
				return fmt.Errorf("%s attachment %q conflicts with %q: a path cannot be a file and a directory",
					what, a.Name, existing)
			}
		}
	}
	for _, a := range norm {
		files[prefix+a.Name] = lfs.Pointer{OID: a.OID, Size: a.Size}.Encode()
	}
	return nil
}

// deleteAttachmentPointers removes every pointer under prefix from an open tree.
func deleteAttachmentPointers(files map[string][]byte, prefix string) {
	for path := range files {
		if strings.HasPrefix(path, prefix) {
			delete(files, path)
		}
	}
}

// WriteIssueAttachments adds or replaces attachments on an issue or one of its
// comments. The owner must already exist in the tree.
func WriteIssueAttachments(g *git.Repo, issueID, commentID string, arts []Attachment, message, actor string) error {
	if len(arts) == 0 {
		return fmt.Errorf("issues: no attachment given")
	}
	norm, err := normaliseAttachments("issue", arts)
	if err != nil {
		return fmt.Errorf("issues: %w", err)
	}
	prefix := issueAttachmentPrefix(issueID, commentID)
	_, err = git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		if commentID != "" {
			if _, err := loadIssueComment(files, issueID, commentID); err != nil {
				return err
			}
		} else {
			if _, err := loadIssueFrom(files, issueID); err != nil {
				return err
			}
		}
		if err := writeAttachmentPointers(files, prefix, "issue", norm); err != nil {
			return err
		}
		return nil
	}, message, actorOr(actor, actor))
	return err
}

// WriteRequestAttachments adds or replaces attachments on a change request or
// one of its comments.
func WriteRequestAttachments(g *git.Repo, requestID, commentID string, arts []Attachment, message, actor string) error {
	if len(arts) == 0 {
		return fmt.Errorf("requests: no attachment given")
	}
	norm, err := normaliseAttachments("request", arts)
	if err != nil {
		return fmt.Errorf("requests: %w", err)
	}
	prefix := requestAttachmentPrefix(requestID, "", commentID)
	_, err = git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		r, err := loadFrom(files, requestID)
		if err != nil {
			return err
		}
		if commentID != "" {
			if _, ok := commentOf(r.Comments, commentID); !ok {
				if _, rv, ok := reviewCommentOf(r, commentID); ok {
					prefix = reviewCommentAttachmentPrefix(requestID, rv.ID, commentID)
				} else {
					return fmt.Errorf("requests: no comment %s on %s", commentID, requestID)
				}
			}
		}
		if err := writeAttachmentPointers(files, prefix, "request", norm); err != nil {
			return err
		}
		return nil
	}, message, actorOr(actor, actor))
	return err
}

// RemoveIssueAttachment removes one attachment pointer from an issue or comment.
func RemoveIssueAttachment(g *git.Repo, issueID, commentID, name, actor string) error {
	if err := artifactpath.Valid(name); err != nil {
		return err
	}
	prefix := issueAttachmentPrefix(issueID, commentID)
	path := prefix + name
	_, err := git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		if _, ok := files[path]; !ok {
			return fmt.Errorf("issues: %s is not attached", name)
		}
		delete(files, path)
		return nil
	}, fmt.Sprintf("issue: remove attachment %s", name), actorOr(actor, actor))
	return err
}

// RemoveRequestAttachment removes one attachment pointer from a change request
// or comment.
func RemoveRequestAttachment(g *git.Repo, requestID, commentID, name, actor string) error {
	if err := artifactpath.Valid(name); err != nil {
		return err
	}
	prefix := requestAttachmentPrefix(requestID, "", commentID)
	path := prefix + name
	_, err := git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		if _, ok := files[path]; !ok {
			return fmt.Errorf("requests: %s is not attached", name)
		}
		delete(files, path)
		return nil
	}, fmt.Sprintf("request: remove attachment %s", name), actorOr(actor, actor))
	return err
}

// parseIssueAttachment parses an attachment path for ParseIssues.
func parseIssueAttachment(path, raw string) (Attachment, string, bool) {
	info, ok := ParseIssueAttachmentPath(path)
	if !ok {
		return Attachment{}, "", false
	}
	a, prob := parseAttachmentPointer(path, info.Name, raw)
	if prob != "" {
		return Attachment{}, prob, true
	}
	return a, "", true
}
