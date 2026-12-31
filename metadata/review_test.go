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
	before, err := g.RevParse(Ref)
	if err != nil {
		t.Fatal(err)
	}
	finding := &Comment{Body: "Line problem", Anchor: &Anchor{Path: "a.go", Side: "new", Line: 1, Blob: sideSHA}}
	comment := &Comment{Body: "A note"}
	res, err := WriteRequestReview(g, req.ID, RequestReviewBatch{
		Review:   &Review{State: ReviewStateChangesRequested, Body: "Review summary"},
		Comments: []*Comment{finding, comment},
	}, "rodent-reviewer", now)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Changed || res.Review == nil || res.Review.State != ReviewStateChangesRequested || res.Review.Body != "Review summary" {
		t.Fatalf("result = %+v", res)
	}
	if len(res.Comments) != 2 || res.Comments[0].ID == "" || res.Comments[0].Head != headSHA || res.Comments[0].Anchor == nil {
		t.Fatalf("comments = %+v", res.Comments)
	}
	if len(res.Comments[1].Attachments) != 0 || res.Comments[1].Anchor != nil {
		t.Fatalf("plain review comment = %+v", res.Comments[1])
	}
	after, _ := g.RevParse(Ref)
	commits, err := g.LogRange(before, after)
	if err != nil || len(commits) != 1 {
		t.Fatalf("batch commits = %v, %v", commits, err)
	}
	stored, err := GetRequest(g, req.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored.Reviews) != 1 || stored.Reviews[0].ID != res.Review.ID ||
		len(stored.Reviews[0].Comments) != 2 || len(stored.Comments) != 0 {
		t.Fatalf("stored request = %+v", stored)
	}
	if got := stored.Reviews[0].Comments[0]; got.ID != res.Comments[0].ID || got.Anchor == nil || strings.TrimSpace(got.Body) != "Line problem" {
		t.Fatalf("stored comment = %+v", got)
	}

	// A reply and resolution in a later submission join the existing review.
	reply, _ := NewReviewComment("Fixed", "rodent-coder", now.Add(time.Minute))
	reply.ReplyTo = res.Comments[0].ID
	res2, err := WriteRequestReview(g, req.ID, RequestReviewBatch{
		Replies:  []*Comment{reply},
		Resolves: []ReviewThreadResolution{{CommentID: res.Comments[0].ID}},
	}, "rodent-coder", now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err != nil || !res2.Changed || len(res2.Replies) != 1 || res2.Replies[0].ReplyTo != res.Comments[0].ID {
		t.Fatalf("reply result = %+v, %v", res2, err)
	}
	if len(res2.Resolved) != 1 || res2.Resolved[0] != res.Comments[0].ID {
		t.Fatalf("resolved = %v", res2.Resolved)
	}
	stored, err = GetRequest(g, req.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored.Reviews[0].Comments) != 3 {
		t.Fatalf("stored comments after reply = %d, want 3", len(stored.Reviews[0].Comments))
	}
	if ts := stored.Threads[res.Comments[0].ID]; ts.State != ThreadResolved || ts.By != "rodent-coder" || ts.Head != headSHA {
		t.Fatalf("thread state = %+v", ts)
	}
	// A batch that only resolves an already-resolved thread is a no-op.
	tip, _ := g.RevParse(Ref)
	res3, err := WriteRequestReview(g, req.ID, RequestReviewBatch{
		Resolves: []ReviewThreadResolution{{CommentID: res.Comments[0].ID}},
	}, "rodent-coder", now.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if res3.Changed {
		t.Fatal("no-op resolution reported a change")
	}
	if tip2, _ := g.RevParse(Ref); tip2 != tip {
		t.Fatalf("no-op moved ref: %s -> %s", tip, tip2)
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
	before, _ := g.RevParse(Ref)
	bad, _ := NewReviewComment("Bad reply", "rodent-reviewer", now)
	_, err = WriteRequestReview(g, req.ID, RequestReviewBatch{
		Replies: []*Comment{bad},
	}, "rodent-reviewer", now)
	if err == nil || !strings.Contains(err.Error(), "reply") {
		t.Fatalf("err = %v, want reply refusal", err)
	}
	after, _ := g.RevParse(Ref)
	if after != before {
		t.Fatalf("rejected batch moved the branch: %s -> %s", before, after)
	}
	_, err = WriteRequestReview(g, req.ID, RequestReviewBatch{
		Review: &Review{State: "ship_it"},
	}, "rodent-reviewer", now)
	if err == nil || !strings.Contains(err.Error(), "review state") {
		t.Fatalf("err = %v, want review state refusal", err)
	}
}

func TestWriteRequestReviewDraftsKeepPayloadOrder(t *testing.T) {
	g := newRequestRepo(t)
	now := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	req, _ := NewRequest("Ordered batch", "body\n", "keenan", "main", headSHA, now)
	if err := CreateRequest(g, req, "keenan"); err != nil {
		t.Fatal(err)
	}
	res, err := WriteRequestReview(g, req.ID, RequestReviewBatch{
		Review:   &Review{Body: "summary"},
		Comments: []*Comment{{Body: "first"}, {Body: "second"}, {Body: "third"}},
	}, "rodent-reviewer", now)
	if err != nil {
		t.Fatal(err)
	}
	stored, _ := GetRequest(g, req.ID)
	var got []string
	for _, c := range stored.Reviews[0].Comments {
		got = append(got, strings.TrimSpace(c.Body))
	}
	want := []string{"first", "second", "third"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("stored order = %v, want %v (%+v)", got, want, res)
	}
}

func TestWriteRequestReviewFillsDefaultsAndKeepsHead(t *testing.T) {
	g := newRequestRepo(t)
	now := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	req, _ := NewRequest("Draft batch", "body\n", "keenan", "main", headSHA, now)
	if err := CreateRequest(g, req, "keenan"); err != nil {
		t.Fatal(err)
	}
	res, err := WriteRequestReview(g, req.ID, RequestReviewBatch{
		Review:   &Review{Body: "summary", Head: sideSHA},
		Comments: []*Comment{{Body: "finding"}},
	}, "rodent-reviewer", now)
	if err != nil {
		t.Fatal(err)
	}
	if res.Review == nil || res.Review.ID == "" || res.Review.Author != "rodent-reviewer" || res.Review.State != ReviewStateCommented || res.Review.Head != sideSHA {
		t.Fatalf("review = %+v", res.Review)
	}
	if len(res.Comments) != 1 || res.Comments[0].ID == "" || res.Comments[0].Head != sideSHA {
		t.Fatalf("comments = %+v", res.Comments)
	}
	if errors.Is(err, ErrNoChange) {
		t.Fatal("unexpected no change")
	}
}
