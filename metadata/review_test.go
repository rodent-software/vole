package metadata

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestWriteRequestReviewAppliesWholeBatchInOneCommit(t *testing.T) {
	g := newRequestRepo(t)
	now := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	req, err := NewRequest("Batch review", "body\n", "keenan", "main", headSHA, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := CreateRequest(g, req, "keenan"); err != nil {
		t.Fatal(err)
	}
	// Seed an existing finding and a plain comment to reply to and resolve.
	existing, err := NewRequestComment("Fix this", "rodent-reviewer", now)
	if err != nil {
		t.Fatal(err)
	}
	existing.Kind = CommentKindFinding
	existing.Head = headSHA
	existing.Anchor = &Anchor{Path: "a.go", Side: "new", Line: 1, Blob: sideSHA}
	if err := AddRequestComment(g, req.ID, existing, "rodent-reviewer"); err != nil {
		t.Fatal(err)
	}
	before, err := g.RevParse(Ref)
	if err != nil {
		t.Fatal(err)
	}

	summary, err := NewRequestComment("Review summary", "rodent-reviewer", now)
	if err != nil {
		t.Fatal(err)
	}
	finding, err := NewRequestComment("Line problem", "rodent-reviewer", now)
	if err != nil {
		t.Fatal(err)
	}
	finding.Kind = CommentKindFinding
	finding.Anchor = &Anchor{Path: "a.go", Side: "new", Line: 1, Blob: sideSHA}
	comment, err := NewRequestComment("A note", "rodent-reviewer", now)
	if err != nil {
		t.Fatal(err)
	}
	reply, err := NewRequestComment("Fixed", "rodent-reviewer", now)
	if err != nil {
		t.Fatal(err)
	}
	reply.ReplyTo = existing.ID

	res, err := WriteRequestReview(g, req.ID, RequestReviewBatch{
		Summary:  summary,
		Comments: []*Comment{finding, comment},
		Replies:  []*Comment{reply},
		Resolves: []ReviewThreadResolution{{CommentID: existing.ID}},
	}, "rodent-reviewer", now)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Changed || res.Summary == nil || res.Summary.ID != summary.ID {
		t.Fatalf("result = %+v", res)
	}
	if len(res.Comments) != 2 || len(res.Replies) != 1 || res.Replies[0].ReplyTo != existing.ID {
		t.Fatalf("result comments = %+v %+v", res.Comments, res.Replies)
	}
	if len(res.Resolved) != 1 || res.Resolved[0] != existing.ID {
		t.Fatalf("resolved = %v", res.Resolved)
	}

	after, err := g.RevParse(Ref)
	if err != nil {
		t.Fatal(err)
	}
	commits, err := g.LogRange(before, after)
	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 1 {
		t.Fatalf("batch wrote %d commits, want 1: %+v", len(commits), commits)
	}

	stored, err := GetRequest(g, req.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored.Comments) != 5 {
		t.Fatalf("stored comments = %d, want 5", len(stored.Comments))
	}
	byID := map[string]Comment{}
	for _, c := range stored.Comments {
		byID[c.ID] = c
	}
	if c := byID[finding.ID]; c.Kind != CommentKindFinding || c.Anchor == nil || c.Head != headSHA {
		t.Fatalf("finding = %+v", c)
	}
	if c := byID[comment.ID]; c.Kind != CommentKindComment || c.Head != headSHA {
		t.Fatalf("comment = %+v", c)
	}
	if c := byID[reply.ID]; c.ReplyTo != existing.ID || c.Kind != CommentKindComment {
		t.Fatalf("reply = %+v", c)
	}
	if ts := stored.Threads[existing.ID]; ts.State != ThreadResolved || ts.By != "rodent-reviewer" || ts.Head != headSHA {
		t.Fatalf("thread state = %+v", ts)
	}

	// A batch that only resolves an already-resolved thread is a no-op.
	res, err = WriteRequestReview(g, req.ID, RequestReviewBatch{
		Resolves: []ReviewThreadResolution{{CommentID: existing.ID}},
	}, "rodent-reviewer", now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if res.Changed {
		t.Fatal("no-op resolution reported a change")
	}
	tip, err := g.RevParse(Ref)
	if err != nil {
		t.Fatal(err)
	}
	if tip != after {
		t.Fatalf("no-op resolution moved the branch: %s -> %s", after, tip)
	}
}

func TestWriteRequestReviewRejectsWholeBatchWithoutCommit(t *testing.T) {
	g := newRequestRepo(t)
	now := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	req, err := NewRequest("Batch validation", "body\n", "keenan", "main", headSHA, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := CreateRequest(g, req, "keenan"); err != nil {
		t.Fatal(err)
	}
	before, err := g.RevParse(Ref)
	if err != nil {
		t.Fatal(err)
	}
	summary, err := NewRequestComment("Good summary", "rodent-reviewer", now)
	if err != nil {
		t.Fatal(err)
	}
	good, err := NewRequestComment("Good", "rodent-reviewer", now)
	if err != nil {
		t.Fatal(err)
	}
	bad, err := NewRequestComment("Bad reply", "rodent-reviewer", now)
	if err != nil {
		t.Fatal(err)
	}
	bad.ReplyTo = "01M5JR2JK29KKMAA1T9MDNTR99"
	_, err = WriteRequestReview(g, req.ID, RequestReviewBatch{
		Summary:  summary,
		Comments: []*Comment{good},
		Replies:  []*Comment{bad},
	}, "rodent-reviewer", now)
	if err == nil || !strings.Contains(err.Error(), "reply_to") {
		t.Fatalf("err = %v, want reply_to refusal", err)
	}
	after, err := g.RevParse(Ref)
	if err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Fatalf("rejected batch moved the branch: %s -> %s", before, after)
	}

	// A bad resolution of a non-finding rejects the new comments too.
	plain, err := NewRequestComment("Plain", "keenan", now)
	if err != nil {
		t.Fatal(err)
	}
	plain.Kind = CommentKindComment
	if err := AddRequestComment(g, req.ID, plain, "keenan"); err != nil {
		t.Fatal(err)
	}
	before, _ = g.RevParse(Ref)
	newComment, _ := NewRequestComment("Another", "rodent-reviewer", now)
	_, err = WriteRequestReview(g, req.ID, RequestReviewBatch{
		Comments: []*Comment{newComment},
		Resolves: []ReviewThreadResolution{{CommentID: plain.ID}},
	}, "rodent-reviewer", now)
	if err == nil || !strings.Contains(err.Error(), "not a finding") {
		t.Fatalf("err = %v, want not a finding", err)
	}
	after, _ = g.RevParse(Ref)
	if after != before {
		t.Fatalf("rejected resolution moved the branch: %s -> %s", before, after)
	}
}

func TestWriteRequestReviewDraftsKeepPayloadOrder(t *testing.T) {
	g := newRequestRepo(t)
	now := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	req, err := NewRequest("Ordered batch", "body\n", "keenan", "main", headSHA, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := CreateRequest(g, req, "keenan"); err != nil {
		t.Fatal(err)
	}
	res, err := WriteRequestReview(g, req.ID, RequestReviewBatch{
		Summary:  &Comment{Body: "summary"},
		Comments: []*Comment{{Body: "first"}, {Body: "second"}, {Body: "third"}},
	}, "rodent-reviewer", now)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := GetRequest(g, req.ID)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range stored.Comments {
		got = append(got, strings.TrimSpace(c.Body))
	}
	want := []string{"summary", "first", "second", "third"}
	if len(got) != len(want) {
		t.Fatalf("stored comments = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("stored order = %v, want %v (ids %v vs result %+v)", got, want, got, res)
		}
	}
}

func TestWriteRequestReviewKeepsSuppliedHead(t *testing.T) {
	g := newRequestRepo(t)
	now := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	req, err := NewRequest("Head batch", "body\n", "keenan", "main", headSHA, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := CreateRequest(g, req, "keenan"); err != nil {
		t.Fatal(err)
	}
	res, err := WriteRequestReview(g, req.ID, RequestReviewBatch{
		Summary:  &Comment{Body: "summary", Head: sideSHA},
		Comments: []*Comment{{Body: "finding", Kind: CommentKindFinding, Head: sideSHA}},
	}, "rodent-reviewer", now)
	if err != nil {
		t.Fatal(err)
	}
	if res.Summary.Head != sideSHA || res.Comments[0].Head != sideSHA {
		t.Fatalf("supplied heads were overwritten: summary=%q comment=%q", res.Summary.Head, res.Comments[0].Head)
	}
	stored, err := GetRequest(g, req.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range stored.Comments {
		if c.Head != sideSHA {
			t.Fatalf("stored head = %q, want %q", c.Head, sideSHA)
		}
	}
}

func TestWriteRequestReviewDraftFillsDefaults(t *testing.T) {
	g := newRequestRepo(t)
	now := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	req, err := NewRequest("Draft batch", "body\n", "keenan", "main", headSHA, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := CreateRequest(g, req, "keenan"); err != nil {
		t.Fatal(err)
	}
	res, err := WriteRequestReview(g, req.ID, RequestReviewBatch{
		Summary:  &Comment{Body: "summary"},
		Comments: []*Comment{{Body: "finding", Kind: CommentKindFinding}},
	}, "rodent-reviewer", now)
	if err != nil {
		t.Fatal(err)
	}
	if res.Summary == nil || res.Summary.ID == "" || res.Summary.Created.IsZero() || res.Summary.Author != "rodent-reviewer" {
		t.Fatalf("summary = %+v", res.Summary)
	}
	if len(res.Comments) != 1 || res.Comments[0].ID == "" || res.Comments[0].Head != headSHA {
		t.Fatalf("comments = %+v", res.Comments)
	}
	if errors.Is(err, ErrNoChange) {
		t.Fatal("unexpected no change")
	}
}
