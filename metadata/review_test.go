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

func TestChangesRequestedSummaryOnlyCreatesResolvableThread(t *testing.T) {
	g := newRequestRepo(t)
	now := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	req, err := NewRequest("Summary finding", "body\n", "keenan", "main", headSHA, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := CreateRequest(g, req, "keenan"); err != nil {
		t.Fatal(err)
	}

	res, err := WriteRequestReview(g, req.ID, RequestReviewBatch{
		Review: &Review{State: ReviewStateChangesRequested, Body: "Please rework the retry path."},
	}, "wilbur", now)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Comments) != 1 || !res.Comments[0].Synthetic ||
		strings.TrimSpace(res.Comments[0].Body) != "Please rework the retry path." {
		t.Fatalf("synthetic comment = %+v", res.Comments)
	}
	threadID := res.Comments[0].ID
	stored, err := GetRequest(g, req.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored.Reviews) != 1 || len(stored.Reviews[0].Comments) != 1 ||
		!stored.Reviews[0].Comments[0].Synthetic {
		t.Fatalf("stored review = %+v", stored.Reviews)
	}
	if open := stored.OpenReviewThreads(); len(open) != 1 || open[0] != threadID {
		t.Fatalf("open review threads = %v, want [%s]", open, threadID)
	}
	if _, err := SetRequestThreadState(g, req.ID, threadID, ThreadResolved, "wilbur", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	stored, _ = GetRequest(g, req.ID)
	if open := stored.OpenReviewThreads(); len(open) != 0 {
		t.Fatalf("open review threads after resolve = %v", open)
	}

	// Reopen the synthetic thread; a later approval from the same reviewer on the
	// same target supersedes the decision and resolves the synthetic thread.
	if _, err := SetRequestThreadState(g, req.ID, threadID, ThreadOpen, "wilbur", now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteRequestReview(g, req.ID, RequestReviewBatch{
		Review: &Review{State: ReviewStateApproved, Body: "Looks good now."},
	}, "wilbur", now.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	stored, _ = GetRequest(g, req.ID)
	if ts := stored.Threads[threadID]; ts.State != ThreadResolved {
		t.Fatalf("synthetic thread after approval = %+v", ts)
	}

	// A changes_requested review with inline comments does not add another one.
	res2, err := WriteRequestReview(g, req.ID, RequestReviewBatch{
		Review:   &Review{State: ReviewStateChangesRequested, Body: "One line below."},
		Comments: []*Comment{{Body: "Fix this line."}},
	}, "wilbur", now.Add(4*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(res2.Comments) != 1 || res2.Comments[0].Synthetic ||
		strings.TrimSpace(res2.Comments[0].Body) != "Fix this line." {
		t.Fatalf("review with inline comment = %+v", res2.Comments)
	}

	// An empty summary still produces a non-empty synthetic thread.
	res3, err := WriteRequestReview(g, req.ID, RequestReviewBatch{
		Review: &Review{State: ReviewStateChangesRequested},
	}, "wilbur", now.Add(5*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(res3.Comments) != 1 || strings.TrimSpace(res3.Comments[0].Body) == "" {
		t.Fatalf("empty-summary synthetic comment = %+v", res3.Comments)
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

func TestWriteRequestReviewApprovalProjection(t *testing.T) {
	g := newRequestRepo(t)
	now := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	req, err := NewRequest("Approval review", "body\n", "keenan", "main", headSHA, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := CreateRequest(g, req, "keenan"); err != nil {
		t.Fatal(err)
	}
	submit := func(author, state string, at time.Time) {
		t.Helper()
		if _, err := WriteRequestReview(g, req.ID, RequestReviewBatch{
			Review:       &Review{State: state, Body: state},
			ExpectedBase: "main",
			ExpectedHead: headSHA,
		}, author, at); err != nil {
			t.Fatalf("review %s by %s: %v", state, author, err)
		}
	}
	submit("wilbur", ReviewStateApproved, now.Add(time.Minute))
	got, err := GetRequest(g, req.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Approvals) != 1 || got.Approvals[0].Principal != "wilbur" ||
		got.Approvals[0].Base != "main" || got.Approvals[0].Head != headSHA {
		t.Fatalf("approvals after approved review = %+v", got.Approvals)
	}
	if rv := got.Reviews[len(got.Reviews)-1]; rv.Base != "main" || rv.Head != headSHA {
		t.Fatalf("review target = %+v", rv)
	}

	// A comment-only review leaves an existing approval intact.
	submit("wilbur", ReviewStateCommented, now.Add(2*time.Minute))
	got, _ = GetRequest(g, req.ID)
	if len(got.Approvals) != 1 {
		t.Fatalf("approval after commented review = %+v", got.Approvals)
	}

	// Requesting changes withdraws the reviewer's approval and blocks the target,
	// even while another reviewer's approval remains.
	submit("albert", ReviewStateApproved, now.Add(3*time.Minute))
	submit("wilbur", ReviewStateChangesRequested, now.Add(4*time.Minute))
	got, _ = GetRequest(g, req.ID)
	if len(got.Approvals) != 1 || got.Approvals[0].Principal != "albert" {
		t.Fatalf("approvals after changes_requested = %+v", got.Approvals)
	}
	if active := got.ActiveChangesRequested(); len(active) != 1 || active[0].Author != "wilbur" {
		t.Fatalf("active changes requested = %+v", active)
	}

	// Approving again clears the block and restores approval.
	submit("wilbur", ReviewStateApproved, now.Add(5*time.Minute))
	got, _ = GetRequest(g, req.ID)
	if len(got.ActiveChangesRequested()) != 0 || len(got.Approvals) != 2 {
		t.Fatalf("after re-approval: approvals %+v active %+v", got.Approvals, got.ActiveChangesRequested())
	}

	// Dismissing withdraws only that reviewer's approval and clears their block.
	submit("wilbur", ReviewStateDismissed, now.Add(6*time.Minute))
	got, _ = GetRequest(g, req.ID)
	if len(got.Approvals) != 1 || got.Approvals[0].Principal != "albert" || len(got.ActiveChangesRequested()) != 0 {
		t.Fatalf("after dismissal: approvals %+v active %+v", got.Approvals, got.ActiveChangesRequested())
	}
}

func TestWriteRequestReviewApprovalValidation(t *testing.T) {
	g := newRequestRepo(t)
	now := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	req, _ := NewRequest("Approval validation", "body\n", "keenan", "main", headSHA, now)
	if err := CreateRequest(g, req, "keenan"); err != nil {
		t.Fatal(err)
	}
	before, _ := g.RevParse(Ref)
	_, err := WriteRequestReview(g, req.ID, RequestReviewBatch{
		Review: &Review{State: ReviewStateApproved},
	}, "keenan", now)
	if err == nil || !strings.Contains(err.Error(), "cannot approve their own request") {
		t.Fatalf("self approval err = %v", err)
	}
	_, err = WriteRequestReview(g, req.ID, RequestReviewBatch{
		Review:       &Review{State: ReviewStateApproved},
		ExpectedBase: "main", ExpectedHead: sideSHA,
	}, "wilbur", now)
	if err == nil || !strings.Contains(err.Error(), "moved from") {
		t.Fatalf("stale target err = %v", err)
	}
	after, _ := g.RevParse(Ref)
	if after != before {
		t.Fatalf("refused reviews moved the branch: %s -> %s", before, after)
	}
	got, _ := GetRequest(g, req.ID)
	if len(got.Approvals) != 0 || len(got.Reviews) != 0 {
		t.Fatalf("refused reviews wrote metadata: %+v", got)
	}

	// An approving review on an older head is recorded as history only when it is
	// not trying to approve, and is refused when it is.
	_, err = WriteRequestReview(g, req.ID, RequestReviewBatch{
		Review: &Review{State: ReviewStateApproved, Head: sideSHA},
	}, "wilbur", now)
	if err == nil || !strings.Contains(err.Error(), "current") {
		t.Fatalf("stale approving review err = %v", err)
	}
}

func TestEditRequestReviewReplacesSummaryWithoutMovingTheReview(t *testing.T) {
	g := newRequestRepo(t)
	now := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	req, err := NewRequest("Editable review", "body\n", "keenan", "main", headSHA, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := CreateRequest(g, req, "keenan"); err != nil {
		t.Fatal(err)
	}
	finding, _ := NewReviewComment("Please fix", "rodent-reviewer", now)
	res, err := WriteRequestReview(g, req.ID, RequestReviewBatch{
		Review:   &Review{State: ReviewStateChangesRequested, Body: "Original summary"},
		Comments: []*Comment{finding},
	}, "rodent-reviewer", now)
	if err != nil {
		t.Fatal(err)
	}
	before := res.Review
	edited, err := EditRequestReview(g, req.ID, before.ID, " **Edited summary**\n", "rodent-reviewer")
	if err != nil {
		t.Fatal(err)
	}
	if edited.ID != before.ID || edited.Author != before.Author || edited.State != before.State ||
		edited.Base != before.Base || edited.Head != before.Head || !edited.Created.Equal(before.Created) {
		t.Fatalf("edit moved review fields: before=%+v after=%+v", before, edited)
	}
	if edited.Body != " **Edited summary**" {
		t.Fatalf("edited body = %q", edited.Body)
	}
	stored, err := GetRequest(g, req.ID)
	if err != nil {
		t.Fatal(err)
	}
	got := stored.Review(before.ID)
	if got == nil || strings.TrimSpace(got.Body) != "**Edited summary**" || got.State != ReviewStateChangesRequested || got.Head != headSHA {
		t.Fatalf("stored review = %+v", got)
	}
	if len(stored.Reviews) != 1 || len(stored.Reviews[0].Comments) != 1 || strings.TrimSpace(stored.Reviews[0].Comments[0].Body) != "Please fix" {
		t.Fatalf("edit changed review comments: %+v", stored.Reviews)
	}
	if len(stored.Approvals) != 0 {
		t.Fatalf("edit changed approvals: %+v", stored.Approvals)
	}

	// The same text is a no-op that keeps the branch tip.
	tip, _ := g.RevParse(Ref)
	if _, err := EditRequestReview(g, req.ID, before.ID, " **Edited summary**", "rodent-reviewer"); err != nil {
		t.Fatal(err)
	}
	if after, _ := g.RevParse(Ref); after != tip {
		t.Fatalf("no-op edit moved the metadata branch: %s -> %s", tip, after)
	}

	// Too-long summaries and unknown reviews are refused without moving the branch.
	if _, err := EditRequestReview(g, req.ID, before.ID, strings.Repeat("x", MaxBodyBytes+1), "rodent-reviewer"); err == nil || !strings.Contains(err.Error(), "review summary") {
		t.Fatalf("too-long summary err = %v", err)
	}
	if _, err := EditRequestReview(g, req.ID, "01ARZ3NDEKTSV4RRFFQ69G5FAV", "Nope", "rodent-reviewer"); err == nil || !strings.Contains(err.Error(), "no review") {
		t.Fatalf("missing review err = %v", err)
	}
	if after, _ := g.RevParse(Ref); after != tip {
		t.Fatalf("refused edit moved the metadata branch: %s -> %s", tip, after)
	}
}
