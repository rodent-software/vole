package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestChangeReviewThreadLifecycleAndJSON(t *testing.T) {
	repo := newCLIRepo(t)
	_, _ = mustCLI(t, func() error { return cmdIssue([]string{"new", "--title", "Linked", "--no-push"}) })
	out, _ := mustCLI(t, func() error {
		return cmdChange([]string{"new", "--title", "Add feature", "--base", "main", "--head", "feature", "-m", "body", "--no-push"})
	})
	requestID := strings.Split(strings.TrimSpace(out), "\t")[0]
	reviewOut, _ := mustCLI(t, func() error {
		return cmdChange([]string{"review", requestID, "--state", "changes_requested", "-m",
			`{"summary":"Review","comments":[{"body":"Fix line one","path":"feature.txt","line":1}]}`, "--no-push"})
	})
	var review reviewOutput
	if err := json.Unmarshal([]byte(reviewOut), &review); err != nil {
		t.Fatalf("review output: %v\n%s", err, reviewOut)
	}
	findingID := review.CommentIDs[0]
	commentOut, _ := mustCLI(t, func() error {
		return cmdChange([]string{"comment", requestID, "-m", "Looks nice", "--no-push"})
	})
	commentID := strings.TrimSpace(commentOut)
	mustCLI(t, func() error {
		return cmdChange([]string{"review", "reply", requestID, findingID, "-m", "Fixed it", "--no-push"})
	})

	readThreads := func() threadsDocument {
		t.Helper()
		out, errs := mustCLI(t, func() error {
			return cmdChange([]string{"threads", requestID, "--format", "json"})
		})
		var doc threadsDocument
		if err := json.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatalf("threads JSON: %v\n%s\n%s", err, out, errs)
		}
		return doc
	}
	doc := readThreads()
	if doc.ChangeRequest != requestID || doc.Head != repo.featureSHA {
		t.Fatalf("thread document = %+v", doc)
	}
	if len(doc.Reviews) != 1 || doc.Reviews[0].ID != review.ReviewID || doc.Reviews[0].State != "changes_requested" ||
		doc.Reviews[0].Head != repo.featureSHA || !strings.Contains(doc.Reviews[0].Summary, "Review") {
		t.Fatalf("review document = %+v", doc.Reviews)
	}
	byID := map[string]threadJSON{}
	for _, th := range doc.Threads {
		byID[th.ID] = th
	}
	finding := byID[findingID]
	if finding.State != "open" || finding.Head != repo.featureSHA || finding.ReviewID != review.ReviewID {
		t.Fatalf("finding = %+v", finding)
	}
	if finding.Anchor == nil || finding.Anchor.Path != "feature.txt" || !finding.Anchor.Current {
		t.Fatalf("finding anchor = %+v", finding.Anchor)
	}
	if len(finding.Replies) != 1 || finding.Replies[0].Head != repo.featureSHA {
		t.Fatalf("finding replies = %+v", finding.Replies)
	}
	if _, ok := byID[commentID]; ok {
		t.Fatalf("discussion comment leaked into review threads: %+v", doc.Threads)
	}
	mustCLI(t, func() error { return cmdChange([]string{"resolve", requestID, findingID, "--no-push"}) })
	doc = readThreads()
	for _, th := range doc.Threads {
		if th.ID == findingID {
			if th.State != "resolved" || th.ResolvedBy != "alice" || th.ResolvedHead != repo.featureSHA || th.ResolvedAt == "" {
				t.Fatalf("resolved finding = %+v", th)
			}
		}
	}
	mustCLI(t, func() error { return cmdChange([]string{"unresolve", requestID, findingID, "--no-push"}) })
	doc = readThreads()
	for _, th := range doc.Threads {
		if th.ID == findingID && th.State != "open" {
			t.Fatalf("reopened finding = %+v", th)
		}
	}
	wantCLIError(t, func() error { return cmdChange([]string{"resolve", requestID, commentID, "--no-push"}) })
	out, _ = mustCLI(t, func() error { return cmdChange([]string{"threads", requestID}) })
	if !strings.Contains(out, findingID) || !strings.Contains(out, "open") {
		t.Fatalf("human threads output = %q", out)
	}
}
