package metadata

import (
	"strings"
	"testing"
	"time"
)

const (
	threadRootID  = "01M5JR2JK29KKMAA1T9MDNTRZ1"
	threadReplyID = "01M5JR2JK29KKMAA1T9MDNTRZ2"
	reviewIDA     = "01M5JR2JK29KKMAA1T9MDNTRZ3"
)

func TestReviewCommentRoundTripAndAnchor(t *testing.T) {
	root := Comment{
		ID: threadRootID, Author: "rodent-reviewer", Created: time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC),
		Body: "Fix this.\n", Head: headSHA,
		Anchor: &Anchor{Path: "a.go", Side: "new", Line: 12, Blob: sideSHA},
	}
	raw, err := RenderReviewComment(&root)
	if err != nil {
		t.Fatal(err)
	}
	got, prob := ParseReviewComment(root.ID, string(raw), "comment")
	if prob != "" {
		t.Fatalf("parse problem: %s", prob)
	}
	if got.Head != headSHA || got.Anchor == nil || got.Anchor.Path != "a.go" || got.Body != "Fix this.\n" {
		t.Fatalf("round trip = %+v", got)
	}
	reply := Comment{ID: threadReplyID, Author: "rodent-coder", Created: root.Created.Add(time.Minute),
		Body: "Done.\n", ReplyTo: root.ID, Head: headSHA}
	raw, err = RenderReviewComment(&reply)
	if err != nil {
		t.Fatal(err)
	}
	got, prob = ParseReviewComment(reply.ID, string(raw), "reply")
	if prob != "" || got.ReplyTo != root.ID || got.Anchor != nil {
		t.Fatalf("reply = %+v, %s", got, prob)
	}
}

func TestRequestThreadValidationAndState(t *testing.T) {
	g := newRequestRepo(t)
	now := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	req, _ := NewRequest("Threads", "body\n", "keenan", "main", headSHA, now)
	if err := CreateRequest(g, req, "keenan"); err != nil {
		t.Fatal(err)
	}
	res, err := WriteRequestReview(g, req.ID, RequestReviewBatch{
		Review:   &Review{State: ReviewStateChangesRequested},
		Comments: []*Comment{{Body: "Fix this"}},
	}, "rodent-reviewer", now)
	if err != nil {
		t.Fatal(err)
	}
	rootID := res.Comments[0].ID
	updated, err := SetRequestThreadState(g, req.ID, rootID, ThreadResolved, "rodent-reviewer", now.Add(time.Minute))
	if err != nil || updated == nil {
		t.Fatalf("resolve: %+v, %v", updated, err)
	}
	if ts := updated.Threads[rootID]; ts.State != ThreadResolved || ts.By != "rodent-reviewer" || ts.Head != headSHA {
		t.Fatalf("thread state = %+v", ts)
	}
	if open := updated.OpenReviewThreads(); len(open) != 0 {
		t.Fatalf("open review threads = %v", open)
	}
	if _, err := SetRequestThreadState(g, req.ID, rootID, ThreadOpen, "rodent-reviewer", now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got := RequestThreadPath(req.ID, rootID); !IsRequestThreadPath(got) {
		t.Fatalf("thread path = %q", got)
	}
	if rid, root, ok := RequestThreadIDs(RequestThreadPath(req.ID, rootID)); !ok || rid != req.ID || root != rootID {
		t.Fatalf("thread ids = %q %q %t", rid, root, ok)
	}
}

func TestOnlyChangesRequestedReviewCommentsAreFindings(t *testing.T) {
	g := newRequestRepo(t)
	now := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	req, _ := NewRequest("Findings", "body\n", "keenan", "main", headSHA, now)
	if err := CreateRequest(g, req, "keenan"); err != nil {
		t.Fatal(err)
	}
	res, err := WriteRequestReview(g, req.ID, RequestReviewBatch{
		Review:   &Review{State: ReviewStateCommented, Body: "A note"},
		Comments: []*Comment{{Body: "Looks good to me"}},
	}, "rodent-reviewer", now)
	if err != nil {
		t.Fatal(err)
	}
	commentID := res.Comments[0].ID
	loaded, err := GetRequest(g, req.ID)
	if err != nil {
		t.Fatal(err)
	}
	if open := loaded.OpenReviewThreads(); len(open) != 0 {
		t.Fatalf("commented review comment became an open finding: %v", open)
	}
	if _, err := SetRequestThreadState(g, req.ID, commentID, ThreadResolved, "rodent-reviewer", now.Add(time.Minute)); err == nil ||
		!strings.Contains(err.Error(), "changes_requested") {
		t.Fatalf("resolving a commented review note = %v, want changes_requested refusal", err)
	}

	// Requesting changes on the same comment's review is what opens a finding;
	// a later decision does not erase the thread, so old findings still need
	// explicit resolution.
	_, err = WriteRequestReview(g, req.ID, RequestReviewBatch{
		Review:   &Review{State: ReviewStateChangesRequested, Body: "Please revise"},
		Comments: []*Comment{{Body: "Fix this line"}},
	}, "rodent-reviewer", now.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	loaded, _ = GetRequest(g, req.ID)
	if open := loaded.OpenReviewThreads(); len(open) != 1 {
		t.Fatalf("changes_requested comment did not open a finding: %v", open)
	}
}

func TestRequestPathHelpersForDiscussionAndReviewComments(t *testing.T) {
	if _, _, _, ok := RequestCommentIDs(RequestCommentPath(reqIDA, threadRootID)); !ok {
		t.Fatal("discussion comment path not recognised")
	}
	reviewComment := ReviewCommentPath(reqIDA, reviewIDA, threadRootID)
	rid, cid, review, ok := RequestCommentIDs(reviewComment)
	if !ok || rid != reqIDA || cid != threadRootID || review != reviewIDA {
		t.Fatalf("review comment ids = %q %q %q %t", rid, cid, review, ok)
	}
	if !IsRequestReviewCommentPath(reviewComment) || !IsRequestCommentPath(reviewComment) {
		t.Fatal("review comment path classification failed")
	}
	if !IsRequestReviewPath(RequestReviewPath(reqIDA, reviewIDA)) {
		t.Fatal("review record path classification failed")
	}
	if !strings.Contains(reviewComment, "/reviews/") {
		t.Fatalf("review comment path = %q", reviewComment)
	}
}
