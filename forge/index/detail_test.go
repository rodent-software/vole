package index

// The detail pages read one issue or change from the index instead of git. These
// tests hold the two readers to the same answer: the rows must assemble into
// exactly what metadata returns from the branch.

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"rodent.software/vole/metadata"
)

func TestIndexIssueMatchesGit(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	iss := createIndexedIssue(t, g, "Rendered from the index", now,
		[]string{"bug", "web"}, []string{"keenan", "wilbur"})
	first := addIssueComment(t, g, iss.ID, "first note", now.Add(time.Minute))
	reply, err := metadata.NewIssueComment("a reply", "wilbur", now.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	reply.ReplyTo = first.ID
	if err := metadata.AddIssueComment(g, iss.ID, reply, "wilbur"); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}

	fromIndex, err := s.Issue(m.ID, iss.ID)
	if err != nil {
		t.Fatal(err)
	}
	fromGit, found, err := metadata.LoadIssueAt(g, metadata.Ref, iss.ID)
	if err != nil || !found {
		t.Fatalf("git load: %v, found=%t", err, found)
	}
	if !reflect.DeepEqual(fromIndex, fromGit) {
		t.Fatalf("index issue differs from git\nindex: %+v\ngit:   %+v", fromIndex, fromGit)
	}
	if _, err := s.Issue(m.ID, "01M5JR2JK29KKMAA1T9MDNTPBZ"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing issue error = %v, want ErrNotFound", err)
	}
}

func TestIndexRequestMatchesGit(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	first := createIndexedIssue(t, g, "First issue", now, nil, nil)
	second := createIndexedIssue(t, g, "Second issue", now.Add(time.Second), nil, nil)
	req := createIndexedRequest(t, g, "A change", now.Add(time.Minute), []string{second.ID, first.ID})

	comment, err := metadata.NewRequestComment("review note", "wilbur", now.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	comment.Anchor = &metadata.Anchor{
		Path: "readme.md", Side: "new", Line: 3, Blob: requestHead,
	}
	if err := metadata.AddRequestComment(g, req.ID, comment, "wilbur"); err != nil {
		t.Fatal(err)
	}
	finding, err := metadata.NewRequestComment("blocking finding", "wilbur", now.Add(2*time.Minute+30*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	finding.Kind = metadata.CommentKindFinding
	finding.Severity = metadata.SeverityBlocking
	finding.Head = requestHead
	finding.Anchor = &metadata.Anchor{
		Path: "readme.md", Side: "new", Line: 1, Blob: requestHead,
	}
	if err := metadata.AddRequestComment(g, req.ID, finding, "wilbur"); err != nil {
		t.Fatal(err)
	}
	if _, err := metadata.SetRequestThreadState(g, req.ID, finding.ID, metadata.ThreadResolved,
		"rodent-coder", now.Add(4*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := metadata.ApproveRequest(g, req.ID, "wilbur", "main", requestHead, now.Add(3*time.Minute), "wilbur"); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}

	fromIndex, err := s.Request(m.ID, req.ID)
	if err != nil {
		t.Fatal(err)
	}
	fromGit, err := metadata.GetRequest(g, req.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(fromIndex, fromGit) {
		t.Fatalf("index request differs from git\nindex: %+v\ngit:   %+v", fromIndex, fromGit)
	}
	if _, err := s.Request(m.ID, "01M5JR2JK29KKMAA1T9MDNTPBZ"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing request error = %v, want ErrNotFound", err)
	}
}

// TestDetailRowsFollowTheBranch pins the freshness rule the pages rely on: a
// push that edits a body is visible in the assembled record after Ensure.
func TestDetailRowsFollowTheBranch(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	iss := createIndexedIssue(t, g, "Before the edit", now, nil, nil)
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	if _, err := metadata.UpdateIssue(g, iss.ID, func(iss *metadata.Issue) error {
		iss.Title = "After the edit"
		iss.Description = "a body written by a second push\n"
		return nil
	}, "keenan"); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	fromIndex, err := s.Issue(m.ID, iss.ID)
	if err != nil {
		t.Fatal(err)
	}
	if fromIndex.Title != "After the edit" || fromIndex.Description != "a body written by a second push\n" {
		t.Fatalf("index issue is stale: %+v", fromIndex)
	}
}

// A finding added and resolved after the first index pass is refreshed through
// the incremental path, not just a full rebuild; its kind, severity, head and
// thread resolution must all match what git returns.
func TestIndexRequestFindingResolutionFollowsIncrementalRefresh(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	iss := createIndexedIssue(t, g, "Linked issue", now, nil, nil)
	req := createIndexedRequest(t, g, "A resolved finding", now.Add(time.Second), []string{iss.ID})
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}

	finding, err := metadata.NewRequestComment("Fix this", "wilbur", now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	finding.Kind = metadata.CommentKindFinding
	finding.Severity = metadata.SeverityBlocking
	finding.Head = requestHead
	finding.Anchor = &metadata.Anchor{
		Path: "readme.md", Side: "new", Line: 2, Blob: requestHead,
	}
	if err := metadata.AddRequestComment(g, req.ID, finding, "wilbur"); err != nil {
		t.Fatal(err)
	}
	if _, err := metadata.SetRequestThreadState(g, req.ID, finding.ID,
		metadata.ThreadResolved, "rodent-coder", now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}

	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	fromIndex, err := s.Request(m.ID, req.ID)
	if err != nil {
		t.Fatal(err)
	}
	fromGit, err := metadata.GetRequest(g, req.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(fromIndex, fromGit) {
		t.Fatalf("incremental index request differs from git\nindex: %+v\ngit:   %+v", fromIndex, fromGit)
	}
	if len(fromIndex.OpenFindings()) != 0 {
		t.Fatalf("open findings = %v, want none", fromIndex.OpenFindings())
	}
}
