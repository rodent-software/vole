package metadata

import (
	"strings"
	"testing"
	"time"

	"rodent.software/vole/core/git"
	voleid "rodent.software/vole/core/id"
	"rodent.software/vole/core/lfs"
)

func TestReviewDraftLifecycleAndSubmissionDrop(t *testing.T) {
	t.Parallel()
	g := newRequestRepo(t)
	now := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	req, err := NewRequest("Draft review", "body\n", "keenan", "main", headSHA, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := CreateRequest(g, req, "keenan"); err != nil {
		t.Fatal(err)
	}
	if err := SaveReviewDraft(g, req.ID, "alice", "main", headSHA, ReviewStateChangesRequested, "First summary", "alice", now); err != nil {
		t.Fatal(err)
	}
	oidA := strings.Repeat("a", 64)
	oidB := strings.Repeat("b", 64)
	comment, err := NewReviewDraftComment("Staged note", "alice", "a.go", 1, "new", now.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	comment.Attachments = []Attachment{{Name: "one.txt", OID: oidA, Size: 3}}
	if err := StageReviewDraftComment(g, req.ID, "alice", "main", headSHA, comment, "alice", now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	draft, found, err := LoadReviewDraft(g, req.ID, "alice")
	if err != nil || !found || draft.State != ReviewStateChangesRequested || draft.Summary != "First summary" {
		t.Fatalf("draft = %+v, found=%v err=%v", draft, found, err)
	}
	if len(draft.Comments) != 1 || draft.Comments[0].ID != comment.ID || len(draft.Comments[0].Attachments) != 1 ||
		draft.Comments[0].Attachments[0].OID != oidA {
		t.Fatalf("draft comments = %+v", draft.Comments)
	}

	// Updating merges a second attachment while keeping the first.
	if err := UpdateReviewDraftComment(g, req.ID, "alice", comment.ID, "Edited staged note",
		[]Attachment{{Name: "two.txt", OID: oidB, Size: 4}}, "alice", now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	draft, _, _ = LoadReviewDraft(g, req.ID, "alice")
	if draft.Comments[0].Body != "Edited staged note" || len(draft.Comments[0].Attachments) != 2 {
		t.Fatalf("draft after update = %+v", draft.Comments)
	}
	if err := RemoveReviewDraftAttachment(g, req.ID, "alice", comment.ID, "one.txt", "alice", now.Add(3*time.Second)); err != nil {
		t.Fatal(err)
	}
	draft, _, _ = LoadReviewDraft(g, req.ID, "alice")
	if len(draft.Comments[0].Attachments) != 1 || draft.Comments[0].Attachments[0].Name != "two.txt" {
		t.Fatalf("draft after attachment removal = %+v", draft.Comments[0].Attachments)
	}

	// Retargeting changes only the target, keeping the summary and comment.
	newHead := strings.Repeat("c", 40)
	if err := RetargetReviewDraft(g, req.ID, "alice", "main", newHead, "alice", now.Add(4*time.Second)); err != nil {
		t.Fatal(err)
	}
	draft, _, _ = LoadReviewDraft(g, req.ID, "alice")
	if draft.Head != newHead || draft.Summary != "First summary" || len(draft.Comments) != 1 {
		t.Fatalf("retargeted draft = %+v", draft)
	}

	// Submitting a review with DropDraft removes the draft in the same commit.
	res, err := WriteRequestReview(g, req.ID, RequestReviewBatch{
		Review:    &Review{State: ReviewStateCommented, Body: "Submitted"},
		DropDraft: true,
	}, "alice", now.Add(5*time.Second))
	if err != nil || res.Review == nil {
		t.Fatalf("write review = %+v, %v", res, err)
	}
	if _, found, err := LoadReviewDraft(g, req.ID, "alice"); err != nil || found {
		t.Fatalf("draft after submit = found=%v err=%v", found, err)
	}
	if _, _, err := LoadReviewDraftAt(g, headCommitWithRequest(t, g, req.ID), req.ID, "alice"); err != nil {
		t.Fatal(err)
	}

	// A malformed draft is refused by the tree validator.
	if _, err := git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		files[ReviewDraftPath(req.ID, "alice")] = []byte("---\nauthor: alice\nbase: main\nhead: bad\nstate: commented\ncreated: 2026-11-02T12:00:00Z\nupdated: 2026-11-02T12:00:00Z\n---\nsummary\n")
		return nil
	}, "bad draft", "alice"); err != nil {
		t.Fatal(err)
	}
	if problems := ValidateRequests(g, Ref); len(problems) == 0 || !strings.Contains(strings.Join(problems, " "), "head must be") {
		t.Fatalf("malformed draft problems = %v", problems)
	}
}

// headCommitWithRequest returns the current metadata commit for a helper read.
func headCommitWithRequest(t *testing.T, g *git.Repo, requestID string) string {
	t.Helper()
	commit, err := g.RevParse(Ref)
	if err != nil {
		t.Fatal(err)
	}
	return commit
}

func TestReviewDraftAttachmentPointerValidation(t *testing.T) {
	t.Parallel()
	g := newRequestRepo(t)
	now := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	req, err := NewRequest("Draft attachment", "body\n", "keenan", "main", headSHA, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := CreateRequest(g, req, "keenan"); err != nil {
		t.Fatal(err)
	}
	oid := strings.Repeat("d", 64)
	comment, _ := NewReviewDraftComment("Note", "alice", "a.go", 1, "new", now)
	comment.Attachments = []Attachment{{Name: "shot.png", OID: oid, Size: 5}}
	if err := StageReviewDraftComment(g, req.ID, "alice", "main", headSHA, comment, "alice", now); err != nil {
		t.Fatal(err)
	}
	path := reviewDraftCommentAttachmentPrefix(req.ID, "alice", comment.ID) + "shot.png"
	raw, err := g.BlobAt(Ref, path)
	if err != nil {
		t.Fatal(err)
	}
	p, ok := lfs.ParsePointer(raw)
	if !ok || p.OID != oid || p.Size != 5 {
		t.Fatalf("draft attachment pointer = %+v, %q", p, raw)
	}
	if info, ok := ParseReviewDraftPath(path); !ok || info.Kind != "attachment" || info.CommentID != comment.ID || info.Author != "alice" {
		t.Fatalf("ParseReviewDraftPath = %+v, %v", info, ok)
	}
}

func TestReviewDraftUpdateNormalisesIDAndReplacesAttachment(t *testing.T) {
	t.Parallel()
	g := newRequestRepo(t)
	now := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	req, err := NewRequest("Draft update", "body\n", "keenan", "main", headSHA, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := CreateRequest(g, req, "keenan"); err != nil {
		t.Fatal(err)
	}
	oidA := strings.Repeat("a", 64)
	oidB := strings.Repeat("b", 64)
	comment, err := NewReviewDraftComment("Staged note", "alice", "a.go", 1, "new", now)
	if err != nil {
		t.Fatal(err)
	}
	comment.Attachments = []Attachment{{Name: "one.txt", OID: oidA, Size: 3}}
	if err := StageReviewDraftComment(g, req.ID, "alice", "main", headSHA, comment, "alice", now); err != nil {
		t.Fatal(err)
	}
	// A lowercase id with a same-name attachment whose pointer changed must
	// update the uppercase path, not return ErrNoChange or write a bad path.
	if err := UpdateReviewDraftComment(g, req.ID, "alice", strings.ToLower(comment.ID), "Staged note",
		[]Attachment{{Name: "one.txt", OID: oidB, Size: 4}}, "alice", now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if problems := ValidateRequests(g, Ref); len(problems) > 0 {
		t.Fatalf("draft update wrote an invalid tree: %v", problems)
	}
	draft, found, err := LoadReviewDraft(g, req.ID, "alice")
	if err != nil || !found || len(draft.Comments) != 1 || len(draft.Comments[0].Attachments) != 1 ||
		draft.Comments[0].Attachments[0].OID != oidB || draft.Comments[0].Attachments[0].Size != 4 {
		t.Fatalf("draft after replacement = %+v, found=%v err=%v", draft, found, err)
	}
}

func TestReviewDraftTreeRejectsOrphanedDraftFiles(t *testing.T) {
	t.Parallel()
	newReq := func(t *testing.T) (*git.Repo, *Request, time.Time) {
		t.Helper()
		g := newRequestRepo(t)
		now := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
		req, err := NewRequest("Draft tree", "body\n", "keenan", "main", headSHA, now)
		if err != nil {
			t.Fatal(err)
		}
		if err := CreateRequest(g, req, "keenan"); err != nil {
			t.Fatal(err)
		}
		return g, req, now
	}

	t.Run("comment without draft", func(t *testing.T) {
		g, req, now := newReq(t)
		c, err := NewReviewDraftComment("Orphan", "alice", "a.go", 1, "new", now)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := renderReviewDraftComment(*c)
		if err != nil {
			t.Fatal(err)
		}
		path := ReviewDraftCommentPath(req.ID, "alice", c.ID)
		if _, err := git.CommitFiles(g, Ref, func(files map[string][]byte) error {
			files[path] = raw
			return nil
		}, "orphan draft comment", "alice"); err != nil {
			t.Fatal(err)
		}
		if problems := ValidateRequests(g, Ref); len(problems) == 0 || !strings.Contains(strings.Join(problems, " "), "draft files exist without") {
			t.Fatalf("orphan comment problems = %v", problems)
		}
	})

	t.Run("attachment without comment", func(t *testing.T) {
		g, req, now := newReq(t)
		if err := SaveReviewDraft(g, req.ID, "alice", "main", headSHA, ReviewStateCommented, "Summary", "alice", now); err != nil {
			t.Fatal(err)
		}
		id, err := voleid.New(now.Add(time.Second))
		if err != nil {
			t.Fatal(err)
		}
		oid := strings.Repeat("e", 64)
		path := reviewDraftCommentAttachmentPrefix(req.ID, "alice", id) + "shot.png"
		if _, err := git.CommitFiles(g, Ref, func(files map[string][]byte) error {
			files[path] = []byte("version https://git-lfs.github.com/spec/v1\noid sha256:" + oid + "\nsize 5\n")
			return nil
		}, "orphan draft attachment", "alice"); err != nil {
			t.Fatal(err)
		}
		if problems := ValidateRequests(g, Ref); len(problems) == 0 || !strings.Contains(strings.Join(problems, " "), "missing draft comment") {
			t.Fatalf("orphan attachment problems = %v", problems)
		}
	})
}
