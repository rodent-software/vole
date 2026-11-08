package index

// The request half of the derived index, and the rule that the incremental path
// and the full rebuild agree: they are two ways of computing the same rows from
// the same branch.

import (
	"strings"
	"testing"
	"time"

	"github.com/rodent-software/vole/core/git"
	"github.com/rodent-software/vole/core/lfs"
	"github.com/rodent-software/vole/metadata"
)

const requestHead = "0123456789abcdef0123456789abcdef01234567"

func createIndexedRequest(t *testing.T, g *git.Repo, title string, at time.Time, closes []string) *metadata.Request {
	t.Helper()
	req, err := metadata.NewRequest(title, "why "+title, "keenan", "main", requestHead, at)
	if err != nil {
		t.Fatal(err)
	}
	req.Closes = closes
	if err := metadata.CreateRequest(g, req, "keenan"); err != nil {
		t.Fatal(err)
	}
	return req
}

func TestEnsureIndexesRequestsCommentsApprovalsAndCloses(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	iss := createIndexedIssue(t, g, "Fixed by the change", now, nil, nil)
	req := createIndexedRequest(t, g, "Land the retry", now.Add(time.Minute), []string{iss.ID})
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}

	rows, err := s.Requests(m.ID, RequestFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("requests = %d, want 1", len(rows))
	}
	if rows[0].ID != req.ID || rows[0].Title != "Land the retry" || rows[0].State != "open" {
		t.Fatalf("row = %+v", rows[0])
	}
	if rows[0].Number != 2 {
		t.Fatalf("request number = %d, want 2 (the issue was #1)", rows[0].Number)
	}
	if rows[0].CommentCount != 0 {
		t.Fatalf("comment count = %d, want 0", rows[0].CommentCount)
	}

	closes, err := s.Closes(m.ID, iss.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(closes) != 1 || closes[0] != req.ID {
		t.Fatalf("closes(%s) = %v, want %s", iss.ID, closes, req.ID)
	}
	byID, err := s.RequestsByID(m.ID, closes)
	if err != nil {
		t.Fatal(err)
	}
	if row, ok := byID[req.ID]; !ok || row.Title != "Land the retry" || row.State != "open" || row.Number != 2 {
		t.Fatalf("RequestsByID(%v) = %+v", closes, byID)
	}

	// A comment and an approval move the branch forward, so the next read is the
	// incremental path rather than the full rebuild.
	comment, err := metadata.NewRequestComment("looks good", "wilbur", now.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.AddRequestComment(g, req.ID, comment, "wilbur"); err != nil {
		t.Fatal(err)
	}
	if _, err := metadata.ApproveRequest(g, req.ID, "wilbur", "main", requestHead, now.Add(3*time.Minute), "wilbur"); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}

	rows, err = s.Requests(m.ID, RequestFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].CommentCount != 1 || rows[0].Number != 2 {
		t.Fatalf("after a comment: rows = %+v, want one row with 1 comment at #2", rows)
	}
	comments, err := s.Comments(m.ID, "request", req.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(comments) != 1 || strings.TrimSpace(comments[0].Body) != "looks good" || comments[0].Author != "wilbur" {
		t.Fatalf("comments = %+v", comments)
	}
	approvals, err := s.Approvals(m.ID, []string{req.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(approvals[req.ID]) != 1 {
		t.Fatalf("approvals = %+v, want one", approvals)
	}
	if a := approvals[req.ID][0]; a.Head != requestHead || a.Base != "main" || a.Principal != "wilbur" {
		t.Fatalf("approval = %+v", a)
	}

	// Closing is an edit: the row changes state, and the number stays.
	if _, err := metadata.SetRequestState(g, req.ID, "closed", "keenan"); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	rows, err = s.Requests(m.ID, RequestFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].State != "closed" || rows[0].Number != 2 {
		t.Fatalf("after closing: rows = %+v", rows)
	}
	if n, err := s.RequestCount(m.ID, "open"); err != nil || n != 0 {
		t.Fatalf("open count = %d, %v; want 0", n, err)
	}
	if n, err := s.RequestCount(m.ID, "closed"); err != nil || n != 1 {
		t.Fatalf("closed count = %d, %v; want 1", n, err)
	}
	open, merged, closed, total, err := s.RequestCounts(m.ID)
	if err != nil || open != 0 || merged != 0 || closed != 1 || total != 1 {
		t.Fatalf("counts = %d/%d/%d/%d, %v; want 0/0/1/1", open, merged, closed, total, err)
	}
}

func TestEnsureUpdatesOneRequestWithoutTouchingTheOther(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	first := createIndexedRequest(t, g, "First change", now, nil)
	second := createIndexedRequest(t, g, "Second change", now.Add(time.Minute), nil)
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}

	comment, err := metadata.NewRequestComment("a note", "keenan", now.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.AddRequestComment(g, first.ID, comment, "keenan"); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}

	rows, err := s.Requests(m.ID, RequestFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("requests = %d, want 2", len(rows))
	}
	numbers := map[string]int{}
	for _, row := range rows {
		numbers[row.ID] = row.Number
	}
	if numbers[first.ID] != 1 || numbers[second.ID] != 2 {
		t.Fatalf("numbers = %v, want first #1 and second #2", numbers)
	}
}

func TestEnsureRemovesADeletedRequestAndKeepsItsNumber(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	gone := createIndexedRequest(t, g, "Will be deleted", now, nil)
	kept := createIndexedRequest(t, g, "Stays", now.Add(time.Minute), nil)
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}

	prefix := metadata.ChangesDir + "/" + gone.ID + "/"
	if _, err := git.CommitFiles(g, metadata.Ref, func(files map[string][]byte) error {
		for path := range files {
			if strings.HasPrefix(path, prefix) {
				delete(files, path)
			}
		}
		return nil
	}, "delete the request", "keenan"); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}

	rows, err := s.Requests(m.ID, RequestFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].ID != kept.ID || rows[0].Number != 2 {
		t.Fatalf("rows = %+v, want only %s at #2", rows, kept.ID)
	}
	approvals, err := s.Approvals(m.ID, []string{gone.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(approvals[gone.ID]) != 0 {
		t.Fatalf("deleted request left approvals: %+v", approvals)
	}
}

// TestIndexRepoMatchesTheIncrementalRows is the contract between the two paths:
// a rebuild from the branch and a series of deltas describe the same repository.
func TestIndexRepoMatchesTheIncrementalRows(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	iss := createIndexedIssue(t, g, "An issue", now, nil, nil)
	req := createIndexedRequest(t, g, "A change", now.Add(time.Minute), []string{iss.ID})
	comment, err := metadata.NewRequestComment("a note", "wilbur", now.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.AddRequestComment(g, req.ID, comment, "wilbur"); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	before, err := s.Requests(m.ID, RequestFilter{})
	if err != nil {
		t.Fatal(err)
	}

	if err := s.IndexRepo(m); err != nil {
		t.Fatal(err)
	}
	after, err := s.Requests(m.ID, RequestFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(before) != len(after) {
		t.Fatalf("incremental rows = %d, rebuilt rows = %d", len(before), len(after))
	}
	for i := range before {
		if before[i] != after[i] {
			t.Fatalf("row %d differs: incremental %+v, rebuilt %+v", i, before[i], after[i])
		}
	}
	comments, err := s.Comments(m.ID, "request", req.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(comments) != 1 || strings.TrimSpace(comments[0].Body) != "a note" {
		t.Fatalf("rebuilt comments = %+v", comments)
	}
}

// TestEnsureIndexesReleaseArtifacts covers the other thing the metadata branch
// holds: the release pointers. The index answers a release page's artifact list
// from the rows, so the tag's files must be complete and sorted.
func TestEnsureIndexesReleaseArtifacts(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	oid := strings.Repeat("ab", 32)
	if _, err := git.CommitFiles(g, metadata.Ref, func(files map[string][]byte) error {
		files[metadata.ReleasePath("v1.0.0", "demo-linux-amd64")] = lfs.Pointer{OID: oid, Size: 1234}.Encode()
		files[metadata.ReleasePath("v1.0.0", "demo-darwin-arm64")] = lfs.Pointer{OID: oid, Size: 5678}.Encode()
		return nil
	}, "release: v1.0.0", "keenan"); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	list, err := s.Artifacts(m.ID, "v1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("artifacts = %+v, want 2", list)
	}
	if list[0].Name != "demo-darwin-arm64" || list[0].Size != 5678 || list[0].OID != oid {
		t.Fatalf("first artifact = %+v", list[0])
	}
	if list[1].Name != "demo-linux-amd64" || list[1].Size != 1234 {
		t.Fatalf("second artifact = %+v", list[1])
	}
	// A tag with nothing attached is empty, not an error and not another tag's
	// files.
	if list, err := s.Artifacts(m.ID, "v2.0.0"); err != nil || len(list) != 0 {
		t.Fatalf("artifacts(v2.0.0) = %+v, %v", list, err)
	}
}

// A push asks whether any open request follows the branch it moved. The answer has
// to be trustworthy or absent: a stale index must say "ask the branch" rather than
// "nobody follows this", because a skipped sync is not repaired afterwards.
func TestRequestsFollowingOnlyAnswersForTheBranchItIndexed(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	followed := createIndexedRequest(t, g, "Follows feature", now, nil)
	if _, err := metadata.SetRequestHead(g, followed.ID, requestHead, "feature", "keenan"); err != nil {
		t.Fatal(err)
	}
	createIndexedRequest(t, g, "Pinned to a commit", now.Add(time.Minute), nil)
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}

	follows, ok, err := s.RequestsFollowing(m, "feature")
	if err != nil {
		t.Fatal(err)
	}
	if !follows || !ok {
		t.Fatalf("feature = follows %v, known %v; want both true", follows, ok)
	}
	follows, ok, err = s.RequestsFollowing(m, "other")
	if err != nil {
		t.Fatal(err)
	}
	if follows || !ok {
		t.Fatalf("other = follows %v, known %v; want a known no", follows, ok)
	}

	// A closed request stops following its branch.
	if _, err := metadata.SetRequestState(g, followed.ID, "closed", "keenan"); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	if follows, ok, err = s.RequestsFollowing(m, "feature"); err != nil || follows || !ok {
		t.Fatalf("closed request: follows %v, known %v, err %v", follows, ok, err)
	}

	// The branch moves and the index is behind: the question is no longer answerable,
	// so the caller has to look.
	createIndexedIssue(t, g, "Moved on", now.Add(2*time.Minute), nil, nil)
	if follows, ok, err = s.RequestsFollowing(m, "feature"); err != nil || ok {
		t.Fatalf("stale index answered: follows %v, known %v, err %v", follows, ok, err)
	}
}
