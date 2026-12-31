package metadata

// Server-side review drafts.
//
// A review is assembled over time: inline comments are staged from the Files
// tab, the summary is written on the conversation page, and the reviewer may
// move between tabs or devices before submitting. Keeping that work in the
// browser made it disappear on another device, on a moved head, or in a
// restricted storage mode. A draft therefore lives on the metadata branch
// beside the change request, keyed by the account that owns it:
//
//	changes/<request>/drafts/<account>/draft.md
//	changes/<request>/drafts/<account>/comments/<ulid>.md
//	changes/<request>/drafts/<account>/comments/<ulid>/attachments/<path>
//
// Draft files are intentionally not part of Request: saving a summary must not
// move the request's activity time or make it look edited. They are validated
// as part of the request tree so a malformed draft cannot land, and an
// attachment pointer on a draft keeps its LFS object reachable until the draft
// is submitted or discarded.

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"rodent.software/vole/core/git"
	voleid "rodent.software/vole/core/id"
	"rodent.software/vole/internal/artifactpath"
)

const reviewDraftDir = "drafts"

var (
	requestDraftRE           = regexp.MustCompile(`^` + regexp.QuoteMeta(ChangesDir) + `/([0-9A-HJKMNP-TV-Z]{26})/` + reviewDraftDir + `/([a-z0-9][a-z0-9_-]{1,31})/draft\.md$`)
	requestDraftCommentRE    = regexp.MustCompile(`^` + regexp.QuoteMeta(ChangesDir) + `/([0-9A-HJKMNP-TV-Z]{26})/` + reviewDraftDir + `/([a-z0-9][a-z0-9_-]{1,31})/comments/([0-9A-HJKMNP-TV-Z]{26})\.md$`)
	requestDraftAttachmentRE = regexp.MustCompile(`^` + regexp.QuoteMeta(ChangesDir) + `/([0-9A-HJKMNP-TV-Z]{26})/` + reviewDraftDir + `/([a-z0-9][a-z0-9_-]{1,31})/comments/([0-9A-HJKMNP-TV-Z]{26})/attachments/(.+)$`)
)

// ReviewDraft is one account's unfinished review on a change request.
type ReviewDraft struct {
	RequestID string
	Author    string
	Base      string
	Head      string
	State     string
	Summary   string
	Created   time.Time
	Updated   time.Time
	Comments  []ReviewDraftComment
}

// ReviewDraftComment is one inline comment staged for a review. Its anchor is
// stored as the path, line and side the reviewer picked; the blob is resolved
// when the review is submitted against the current head.
type ReviewDraftComment struct {
	ID          string
	Author      string
	Created     time.Time
	Body        string
	Path        string
	Line        int
	Side        string
	Attachments []Attachment
}

// ReviewDraftPath is where one account's draft record lives.
func ReviewDraftPath(requestID, author string) string {
	return reviewDraftPrefix(requestID, author) + "draft.md"
}

// ReviewDraftCommentPath is where one staged inline comment lives.
func ReviewDraftCommentPath(requestID, author, commentID string) string {
	return reviewDraftPrefix(requestID, author) + commentsDir + "/" + commentID + ".md"
}

func reviewDraftPrefix(requestID, author string) string {
	return fmt.Sprintf("%s/%s/%s/%s/", ChangesDir, requestID, reviewDraftDir, author)
}

func reviewDraftCommentAttachmentPrefix(requestID, author, commentID string) string {
	return reviewDraftPrefix(requestID, author) + commentsDir + "/" + commentID + "/attachments/"
}

// ReviewDraftPathInfo is what a draft metadata path names.
type ReviewDraftPathInfo struct {
	RequestID string
	Author    string
	CommentID string
	Name      string
	Kind      string // draft, comment, attachment
}

// ParseReviewDraftPath reports whether path is part of an account's review draft.
func ParseReviewDraftPath(path string) (ReviewDraftPathInfo, bool) {
	if m := requestDraftAttachmentRE.FindStringSubmatch(path); m != nil {
		return ReviewDraftPathInfo{RequestID: m[1], Author: m[2], CommentID: m[3], Name: m[4], Kind: "attachment"}, true
	}
	if m := requestDraftCommentRE.FindStringSubmatch(path); m != nil {
		return ReviewDraftPathInfo{RequestID: m[1], Author: m[2], CommentID: m[3], Kind: "comment"}, true
	}
	if m := requestDraftRE.FindStringSubmatch(path); m != nil {
		return ReviewDraftPathInfo{RequestID: m[1], Author: m[2], Kind: "draft"}, true
	}
	return ReviewDraftPathInfo{}, false
}

// IsReviewDraftPath reports whether path belongs to a review draft.
func IsReviewDraftPath(path string) bool {
	_, ok := ParseReviewDraftPath(path)
	return ok
}

func parseReviewDraftRecord(raw, path, requestID, author string) (ReviewDraft, string) {
	d := ReviewDraft{RequestID: requestID, Author: author, State: ReviewStateCommented}
	head, body, err := Split([]byte(raw))
	if err != nil {
		return d, fmt.Sprintf("%s: %v", path, err)
	}
	var m struct {
		Author  string `yaml:"author"`
		Base    string `yaml:"base"`
		Head    string `yaml:"head"`
		State   string `yaml:"state"`
		Created string `yaml:"created"`
		Updated string `yaml:"updated"`
	}
	if err := Decode(head, &m); err != nil {
		return d, fmt.Sprintf("%s: cannot parse frontmatter: %v", path, err)
	}
	if err := Text(head, "author", m.Author); err != nil {
		return d, fmt.Sprintf("%s: author: %v", path, err)
	}
	d.Author = strings.TrimSpace(m.Author)
	if d.Author == "" {
		return d, fmt.Sprintf("%s: author is required", path)
	}
	if !assigneeRE.MatchString(d.Author) {
		return d, fmt.Sprintf("%s: author %q is not an account name", path, d.Author)
	}
	if d.Author != author {
		return d, fmt.Sprintf("%s: draft belongs to %s, not %s", path, author, d.Author)
	}
	d.Base = strings.TrimSpace(m.Base)
	if !validBranchName(d.Base) {
		return d, fmt.Sprintf("%s: base must name the branch the draft was written against", path)
	}
	d.Head = strings.TrimSpace(m.Head)
	if !shaRE.MatchString(d.Head) {
		return d, fmt.Sprintf("%s: head must be the full 40-character commit id the draft targets", path)
	}
	d.State = strings.TrimSpace(m.State)
	if d.State == "" {
		d.State = ReviewStateCommented
	}
	if !ValidReviewState(d.State) {
		return d, fmt.Sprintf("%s: state must be one of %s, got %q", path, strings.Join(reviewStates, ", "), d.State)
	}
	if d.Created, err = time.Parse(time.RFC3339, m.Created); err != nil {
		return d, fmt.Sprintf("%s: created must be RFC3339: %v", path, err)
	}
	if m.Updated != "" {
		if d.Updated, err = time.Parse(time.RFC3339, m.Updated); err != nil {
			return d, fmt.Sprintf("%s: updated must be RFC3339: %v", path, err)
		}
	} else {
		d.Updated = d.Created
	}
	d.Summary = strings.TrimRight(strings.TrimLeft(body, "\n"), "\n")
	if problems := bodyProblems(path, d.Summary); len(problems) > 0 {
		return d, problems[0]
	}
	return d, ""
}

func renderReviewDraftRecord(d ReviewDraft) ([]byte, error) {
	doc := NewDoc()
	doc.Word("author", d.Author)
	doc.Word("state", d.State)
	doc.Word("base", d.Base)
	doc.Word("head", d.Head)
	doc.Word("created", d.Created.UTC().Format(time.RFC3339))
	doc.Word("updated", d.Updated.UTC().Format(time.RFC3339))
	return doc.Bytes(strings.TrimRight(d.Summary, "\n"))
}

func validateReviewDraftTarget(path string, line int, side string) string {
	if path == "" {
		return "a staged review comment needs a path"
	}
	if strings.HasPrefix(path, "/") || strings.Contains(path, "..") || path != strings.TrimSpace(path) {
		return fmt.Sprintf("anchor path %q must be relative to the repository root", path)
	}
	if side == "" {
		side = "new"
	}
	if side != "new" && side != "old" {
		return fmt.Sprintf("anchor side must be \"new\" or \"old\", got %q", side)
	}
	if line < 1 {
		return fmt.Sprintf("anchor line must be 1 or more, got %d", line)
	}
	return ""
}

func parseReviewDraftComment(id, raw, path, author string) (ReviewDraftComment, string) {
	c := ReviewDraftComment{ID: id, Author: author, Side: "new"}
	head, body, err := Split([]byte(raw))
	if err != nil {
		return c, fmt.Sprintf("%s: %v", path, err)
	}
	var m struct {
		Author  string `yaml:"author"`
		Created string `yaml:"created"`
		Path    string `yaml:"path"`
		Side    string `yaml:"side"`
		Line    int    `yaml:"line"`
	}
	if err := Decode(head, &m); err != nil {
		return c, fmt.Sprintf("%s: cannot parse frontmatter: %v", path, err)
	}
	if err := Text(head, "author", m.Author); err != nil {
		return c, fmt.Sprintf("%s: author: %v", path, err)
	}
	c.Author = strings.TrimSpace(m.Author)
	if c.Author == "" {
		return c, fmt.Sprintf("%s: author is required", path)
	}
	if c.Author != author {
		return c, fmt.Sprintf("%s: staged comment belongs to %s, not %s", path, author, c.Author)
	}
	if c.Created, err = time.Parse(time.RFC3339, m.Created); err != nil {
		return c, fmt.Sprintf("%s: created is required and must be RFC3339: %v", path, err)
	}
	c.Path = strings.TrimSpace(m.Path)
	c.Side = strings.TrimSpace(m.Side)
	if c.Side == "" {
		c.Side = "new"
	}
	c.Line = m.Line
	if prob := validateReviewDraftTarget(c.Path, c.Line, c.Side); prob != "" {
		return c, fmt.Sprintf("%s: %s", path, prob)
	}
	c.Body = strings.TrimRight(strings.TrimLeft(body, "\n"), "\n")
	if strings.TrimSpace(c.Body) == "" {
		return c, fmt.Sprintf("%s: a staged review comment needs a body", path)
	}
	if problems := bodyProblems(path, c.Body); len(problems) > 0 {
		return c, problems[0]
	}
	return c, ""
}

func renderReviewDraftComment(c ReviewDraftComment) ([]byte, error) {
	doc := NewDoc()
	doc.Word("author", c.Author)
	doc.Word("created", c.Created.UTC().Format(time.RFC3339))
	doc.Word("path", c.Path)
	doc.Word("side", c.Side)
	doc.Word("line", strconv.Itoa(c.Line))
	return doc.Bytes(strings.TrimRight(c.Body, "\n"))
}

// NewReviewDraftComment builds a staged comment with a fresh id.
func NewReviewDraftComment(body, author, path string, line int, side string, now time.Time) (*ReviewDraftComment, error) {
	id, err := voleid.New(now)
	if err != nil {
		return nil, err
	}
	if side == "" {
		side = "new"
	}
	c := &ReviewDraftComment{
		ID: id, Author: strings.TrimSpace(author), Created: now.UTC(),
		Body: strings.TrimSpace(body), Path: strings.TrimSpace(path), Line: line, Side: side,
	}
	if strings.TrimSpace(c.Body) == "" {
		return nil, fmt.Errorf("a staged review comment needs a body")
	}
	if problems := bodyProblems("review comment", c.Body); len(problems) > 0 {
		return nil, fmt.Errorf("%s", problems[0])
	}
	if c.Author == "" || !assigneeRE.MatchString(c.Author) {
		return nil, fmt.Errorf("%q is not an account name", c.Author)
	}
	if prob := validateReviewDraftTarget(c.Path, c.Line, c.Side); prob != "" {
		return nil, fmt.Errorf("%s", prob)
	}
	return c, nil
}

// LoadReviewDraft reads one account's draft on a request. A missing draft is
// (nil, false, nil).
func LoadReviewDraft(g *git.Repo, requestID, author string) (*ReviewDraft, bool, error) {
	commit, err := g.RevParse(Ref)
	if err != nil {
		return nil, false, nil
	}
	return LoadReviewDraftAt(g, commit, requestID, author)
}

// LoadReviewDraftAt reads a draft at a commit that has already been resolved.
func LoadReviewDraftAt(g *git.Repo, commit, requestID, author string) (*ReviewDraft, bool, error) {
	if commit == "" || commit == git.ZeroSHA || !assigneeRE.MatchString(author) || !voleid.Valid(requestID) {
		return nil, false, nil
	}
	contents, err := readMetadata(g, commit, strings.TrimSuffix(reviewDraftPrefix(requestID, author), "/"))
	if err != nil {
		return nil, false, err
	}
	if len(contents) == 0 {
		return nil, false, nil
	}
	files := make(map[string][]byte, len(contents))
	for p, raw := range contents {
		files[p] = []byte(raw)
	}
	draft, found, err := loadReviewDraftFromFiles(files, requestID, author)
	if err != nil {
		return nil, false, err
	}
	if !found {
		return nil, false, nil
	}
	return draft, true, nil
}

func loadReviewDraftFromFiles(files map[string][]byte, requestID, author string) (*ReviewDraft, bool, error) {
	prefix := reviewDraftPrefix(requestID, author)
	draftPath := ReviewDraftPath(requestID, author)
	var draft *ReviewDraft
	comments := map[string]*ReviewDraftComment{}
	type pendingAttachment struct {
		commentID string
		name      string
		att       Attachment
		path      string
	}
	var pending []pendingAttachment
	paths := make([]string, 0)
	for path := range files {
		if strings.HasPrefix(path, prefix) {
			paths = append(paths, path)
		}
	}
	sort.Strings(paths)
	for _, path := range paths {
		if path == draftPath {
			d, prob := parseReviewDraftRecord(string(files[path]), path, requestID, author)
			if prob != "" {
				return nil, false, fmt.Errorf("%s", prob)
			}
			draft = &d
			continue
		}
		if m := requestDraftCommentRE.FindStringSubmatch(path); m != nil {
			if m[1] != requestID || m[2] != author {
				continue
			}
			c, prob := parseReviewDraftComment(m[3], string(files[path]), path, author)
			if prob != "" {
				return nil, false, fmt.Errorf("%s", prob)
			}
			comments[c.ID] = &c
			continue
		}
		if m := requestDraftAttachmentRE.FindStringSubmatch(path); m != nil {
			if m[1] != requestID || m[2] != author {
				continue
			}
			a, prob := parseAttachmentPointer(path, m[4], string(files[path]))
			if prob != "" {
				return nil, false, fmt.Errorf("%s", prob)
			}
			pending = append(pending, pendingAttachment{commentID: m[3], name: m[4], att: a, path: path})
			continue
		}
		return nil, false, fmt.Errorf("%s: not part of the review draft format", path)
	}
	if draft == nil {
		if len(comments) > 0 || len(pending) > 0 {
			return nil, false, fmt.Errorf("%s: draft files exist without %s", prefix, draftPath)
		}
		return nil, false, nil
	}
	for _, p := range pending {
		c := comments[p.commentID]
		if c == nil {
			return nil, false, fmt.Errorf("%s: attachment belongs to missing draft comment %s", p.path, p.commentID)
		}
		c.Attachments = append(c.Attachments, p.att)
	}
	draft.Comments = make([]ReviewDraftComment, 0, len(comments))
	for _, c := range comments {
		norm, err := normaliseAttachments("review draft comment", c.Attachments)
		if err != nil {
			return nil, false, err
		}
		c.Attachments = norm
		draft.Comments = append(draft.Comments, *c)
	}
	sort.Slice(draft.Comments, func(i, j int) bool {
		if !draft.Comments[i].Created.Equal(draft.Comments[j].Created) {
			return draft.Comments[i].Created.Before(draft.Comments[j].Created)
		}
		return draft.Comments[i].ID < draft.Comments[j].ID
	})
	return draft, true, nil
}

func deleteReviewDraftFiles(files map[string][]byte, requestID, author string) {
	prefix := reviewDraftPrefix(requestID, author)
	for path := range files {
		if strings.HasPrefix(path, prefix) {
			delete(files, path)
		}
	}
}

// SaveReviewDraft saves the summary and decision of a draft. When a draft
// already exists its target base/head are kept, so autosaving on a stale draft
// does not silently retarget it; use RetargetReviewDraft for that explicit act.
func SaveReviewDraft(g *git.Repo, requestID, author, base, head, state, summary, actor string, now time.Time) error {
	author = strings.TrimSpace(author)
	state = strings.TrimSpace(state)
	if !assigneeRE.MatchString(author) {
		return fmt.Errorf("requests: %q is not an account name", author)
	}
	if state == "" {
		state = ReviewStateCommented
	}
	if !ValidReviewState(state) {
		return fmt.Errorf("requests: review state must be one of %s, got %q", strings.Join(reviewStates, ", "), state)
	}
	if problems := bodyProblems("review summary", summary); len(problems) > 0 {
		return fmt.Errorf("requests: %s", problems[0])
	}
	now = now.UTC()
	draftPath := ReviewDraftPath(requestID, author)
	_, err := git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		if _, err := loadFrom(files, requestID); err != nil {
			return err
		}
		existing, found, err := loadReviewDraftFromFiles(files, requestID, author)
		if err != nil {
			return err
		}
		var draft ReviewDraft
		if found {
			draft = *existing
			if draft.State == state && strings.TrimRight(draft.Summary, "\n") == strings.TrimRight(summary, "\n") {
				return ErrNoChange
			}
			draft.State = state
			draft.Summary = summary
			draft.Updated = now
		} else {
			base = strings.TrimSpace(base)
			head = strings.TrimSpace(head)
			if !validBranchName(base) {
				return fmt.Errorf("requests: draft base %q is not a branch name", base)
			}
			if !shaRE.MatchString(head) {
				return fmt.Errorf("requests: draft head must be a full commit id")
			}
			draft = ReviewDraft{
				RequestID: requestID, Author: author, Base: base, Head: head,
				State: state, Summary: summary, Created: now, Updated: now,
			}
		}
		raw, err := renderReviewDraftRecord(draft)
		if err != nil {
			return err
		}
		files[draftPath] = raw
		return nil
	}, fmt.Sprintf("request: review draft %s", requestID), actorOr(actor, author))
	if errors.Is(err, ErrNoChange) {
		return nil
	}
	return err
}

// RetargetReviewDraft moves a draft explicitly to a new base and head.
func RetargetReviewDraft(g *git.Repo, requestID, author, base, head, actor string, now time.Time) error {
	base = strings.TrimSpace(base)
	head = strings.TrimSpace(head)
	if !validBranchName(base) {
		return fmt.Errorf("requests: draft base %q is not a branch name", base)
	}
	if !shaRE.MatchString(head) {
		return fmt.Errorf("requests: draft head must be a full commit id")
	}
	now = now.UTC()
	draftPath := ReviewDraftPath(requestID, author)
	_, err := git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		if _, err := loadFrom(files, requestID); err != nil {
			return err
		}
		draft, found, err := loadReviewDraftFromFiles(files, requestID, author)
		if err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("requests: there is no review draft to retarget")
		}
		if draft.Base == base && draft.Head == head {
			return ErrNoChange
		}
		draft.Base = base
		draft.Head = head
		draft.Updated = now
		raw, err := renderReviewDraftRecord(*draft)
		if err != nil {
			return err
		}
		files[draftPath] = raw
		return nil
	}, fmt.Sprintf("request: review draft retarget %s", requestID), actorOr(actor, author))
	if errors.Is(err, ErrNoChange) {
		return nil
	}
	return err
}

// StageReviewDraftComment appends one inline comment, with its attachments, to
// the account's draft. A draft is created on the current base/head when none
// exists yet.
func StageReviewDraftComment(g *git.Repo, requestID, author, base, head string, comment *ReviewDraftComment, actor string, now time.Time) error {
	if comment == nil {
		return fmt.Errorf("requests: no review comment given")
	}
	author = strings.TrimSpace(author)
	if !assigneeRE.MatchString(author) {
		return fmt.Errorf("requests: %q is not an account name", author)
	}
	now = now.UTC()
	if comment.Created.IsZero() {
		comment.Created = now
	}
	comment.Author = author
	comment.ID = strings.ToUpper(strings.TrimSpace(comment.ID))
	if comment.ID == "" {
		id, err := voleid.New(comment.Created)
		if err != nil {
			return err
		}
		comment.ID = id
	}
	if !voleid.Valid(comment.ID) {
		return fmt.Errorf("requests: staged comment id %q is not a ULID", comment.ID)
	}
	comment.Body = strings.TrimSpace(comment.Body)
	if comment.Body == "" {
		return fmt.Errorf("requests: a staged review comment needs a body")
	}
	if problems := bodyProblems("review comment", comment.Body); len(problems) > 0 {
		return fmt.Errorf("requests: %s", problems[0])
	}
	comment.Path = strings.TrimSpace(comment.Path)
	comment.Side = strings.TrimSpace(comment.Side)
	if comment.Side == "" {
		comment.Side = "new"
	}
	if prob := validateReviewDraftTarget(comment.Path, comment.Line, comment.Side); prob != "" {
		return fmt.Errorf("requests: %s", prob)
	}
	normAtts, err := normaliseAttachments("review draft comment", comment.Attachments)
	if err != nil {
		return fmt.Errorf("requests: %w", err)
	}
	comment.Attachments = normAtts
	draftPath := ReviewDraftPath(requestID, author)
	commentPath := ReviewDraftCommentPath(requestID, author, comment.ID)
	_, err = git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		if _, err := loadFrom(files, requestID); err != nil {
			return err
		}
		draft, found, err := loadReviewDraftFromFiles(files, requestID, author)
		if err != nil {
			return err
		}
		if !found {
			base = strings.TrimSpace(base)
			head = strings.TrimSpace(head)
			if !validBranchName(base) {
				return fmt.Errorf("requests: draft base %q is not a branch name", base)
			}
			if !shaRE.MatchString(head) {
				return fmt.Errorf("requests: draft head must be a full commit id")
			}
			draft = &ReviewDraft{
				RequestID: requestID, Author: author, Base: base, Head: head,
				State: ReviewStateCommented, Created: now, Updated: now,
			}
		}
		if _, exists := files[commentPath]; exists {
			return fmt.Errorf("requests: staged review comment %s already exists", comment.ID)
		}
		draft.Updated = now
		draftRaw, err := renderReviewDraftRecord(*draft)
		if err != nil {
			return err
		}
		files[draftPath] = draftRaw
		raw, err := renderReviewDraftComment(*comment)
		if err != nil {
			return err
		}
		files[commentPath] = raw
		if err := writeAttachmentPointers(files, reviewDraftCommentAttachmentPrefix(requestID, author, comment.ID), "review draft comment", comment.Attachments); err != nil {
			return fmt.Errorf("requests: %w", err)
		}
		return nil
	}, fmt.Sprintf("request: stage review comment on %s", requestID), actorOr(actor, author))
	return err
}

// UpdateReviewDraftComment replaces a staged comment's body and adds or
// replaces any new attachments while keeping the ones already staged.
func UpdateReviewDraftComment(g *git.Repo, requestID, author, commentID, body string, newAtts []Attachment, actor string, now time.Time) error {
	body = strings.TrimSpace(body)
	if body == "" {
		return fmt.Errorf("requests: a staged review comment needs a body")
	}
	if problems := bodyProblems("review comment", body); len(problems) > 0 {
		return fmt.Errorf("requests: %s", problems[0])
	}
	now = now.UTC()
	commentPath := ReviewDraftCommentPath(requestID, author, commentID)
	_, err := git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		if _, err := loadFrom(files, requestID); err != nil {
			return err
		}
		draft, found, err := loadReviewDraftFromFiles(files, requestID, author)
		if err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("requests: there is no review draft on %s", requestID)
		}
		var target *ReviewDraftComment
		for i := range draft.Comments {
			if draft.Comments[i].ID == strings.ToUpper(strings.TrimSpace(commentID)) {
				target = &draft.Comments[i]
				break
			}
		}
		if target == nil {
			return fmt.Errorf("requests: no staged review comment %s", commentID)
		}
		changed := target.Body != body
		target.Body = body
		// New uploads with the same name replace the old file; existing names
		// not uploaded again stay attached.
		byName := make(map[string]Attachment, len(target.Attachments)+len(newAtts))
		for _, a := range target.Attachments {
			byName[a.Name] = a
		}
		for _, a := range newAtts {
			if _, exists := byName[a.Name]; !exists {
				changed = true
			}
			byName[a.Name] = a
		}
		merged := make([]Attachment, 0, len(byName))
		for _, a := range byName {
			merged = append(merged, a)
		}
		norm, err := normaliseAttachments("review draft comment", merged)
		if err != nil {
			return fmt.Errorf("requests: %w", err)
		}
		target.Attachments = norm
		if !changed {
			return ErrNoChange
		}
		raw, err := renderReviewDraftComment(*target)
		if err != nil {
			return err
		}
		files[commentPath] = raw
		if err := writeAttachmentPointers(files, reviewDraftCommentAttachmentPrefix(requestID, author, target.ID), "review draft comment", norm); err != nil {
			return fmt.Errorf("requests: %w", err)
		}
		draft.Updated = now
		draftRaw, err := renderReviewDraftRecord(*draft)
		if err != nil {
			return err
		}
		files[ReviewDraftPath(requestID, author)] = draftRaw
		return nil
	}, fmt.Sprintf("request: update staged review comment on %s", requestID), actorOr(actor, author))
	if errors.Is(err, ErrNoChange) {
		return nil
	}
	return err
}

// DeleteReviewDraftComment removes one staged comment and its attachment pointers.
func DeleteReviewDraftComment(g *git.Repo, requestID, author, commentID, actor string, now time.Time) error {
	commentID = strings.ToUpper(strings.TrimSpace(commentID))
	now = now.UTC()
	commentPath := ReviewDraftCommentPath(requestID, author, commentID)
	_, err := git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		if _, err := loadFrom(files, requestID); err != nil {
			return err
		}
		draft, found, err := loadReviewDraftFromFiles(files, requestID, author)
		if err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("requests: there is no review draft on %s", requestID)
		}
		foundComment := false
		for _, c := range draft.Comments {
			if c.ID == commentID {
				foundComment = true
				break
			}
		}
		if !foundComment {
			return fmt.Errorf("requests: no staged review comment %s", commentID)
		}
		delete(files, commentPath)
		deleteAttachmentPointers(files, reviewDraftCommentAttachmentPrefix(requestID, author, commentID))
		draft.Updated = now
		raw, err := renderReviewDraftRecord(*draft)
		if err != nil {
			return err
		}
		files[ReviewDraftPath(requestID, author)] = raw
		return nil
	}, fmt.Sprintf("request: remove staged review comment on %s", requestID), actorOr(actor, author))
	return err
}

// RemoveReviewDraftAttachment removes one attachment pointer from a staged comment.
func RemoveReviewDraftAttachment(g *git.Repo, requestID, author, commentID, name, actor string, now time.Time) error {
	if err := artifactpath.Valid(name); err != nil {
		return fmt.Errorf("requests: %w", err)
	}
	commentID = strings.ToUpper(strings.TrimSpace(commentID))
	path := reviewDraftCommentAttachmentPrefix(requestID, author, commentID) + name
	now = now.UTC()
	_, err := git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		if _, err := loadFrom(files, requestID); err != nil {
			return err
		}
		draft, found, err := loadReviewDraftFromFiles(files, requestID, author)
		if err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("requests: there is no review draft on %s", requestID)
		}
		if _, ok := files[path]; !ok {
			return fmt.Errorf("requests: %s is not attached to staged comment %s", name, commentID)
		}
		delete(files, path)
		draft.Updated = now
		raw, err := renderReviewDraftRecord(*draft)
		if err != nil {
			return err
		}
		files[ReviewDraftPath(requestID, author)] = raw
		return nil
	}, fmt.Sprintf("request: remove staged attachment on %s", requestID), actorOr(actor, author))
	return err
}

// DeleteReviewDraft discards one account's draft and all its staged comments
// and attachment pointers.
func DeleteReviewDraft(g *git.Repo, requestID, author, actor string) error {
	prefix := reviewDraftPrefix(requestID, author)
	_, err := git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		removed := false
		for path := range files {
			if strings.HasPrefix(path, prefix) {
				delete(files, path)
				removed = true
			}
		}
		if !removed {
			return ErrNoChange
		}
		return nil
	}, fmt.Sprintf("request: discard review draft on %s", requestID), actorOr(actor, author))
	if errors.Is(err, ErrNoChange) {
		return nil
	}
	return err
}

// validateDraftPaths is used by ParseRequests for drafts it encounters while
// loading a request tree. It validates the same shape the draft reader expects
// without needing to materialise the request.
func validateDraftFile(path, raw string, problems *[]string) {
	if m := requestDraftRE.FindStringSubmatch(path); m != nil {
		if _, prob := parseReviewDraftRecord(raw, path, m[1], m[2]); prob != "" {
			*problems = append(*problems, prob)
		}
		return
	}
	if m := requestDraftCommentRE.FindStringSubmatch(path); m != nil {
		if _, prob := parseReviewDraftComment(m[3], raw, path, m[2]); prob != "" {
			*problems = append(*problems, prob)
		}
		return
	}
	if m := requestDraftAttachmentRE.FindStringSubmatch(path); m != nil {
		if err := artifactpath.Valid(m[4]); err != nil {
			*problems = append(*problems, fmt.Sprintf("%s: %v", path, err))
			return
		}
		if _, prob := parseAttachmentPointer(path, m[4], raw); prob != "" {
			*problems = append(*problems, prob)
		}
	}
}
