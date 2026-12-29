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
	findingOut, _ := mustCLI(t, func() error {
		return cmdChange([]string{"comment", requestID, "-m", "Fix line one", "--path", "feature.txt", "--line", "1", "--kind", "finding", "--severity", "blocking", "--no-push"})
	})
	findingID := strings.TrimSpace(findingOut)
	commentOut, _ := mustCLI(t, func() error {
		return cmdChange([]string{"comment", requestID, "-m", "Looks nice", "--path", "feature.txt", "--line", "1", "--no-push"})
	})
	commentID := strings.TrimSpace(commentOut)
	replyOut, _ := mustCLI(t, func() error {
		return cmdChange([]string{"comment", requestID, "-m", "Fixed it", "--reply-to", findingID, "--no-push"})
	})
	replyID := strings.TrimSpace(replyOut)
	if findingID == "" || commentID == "" || replyID == "" {
		t.Fatalf("ids = %q %q %q", findingID, commentID, replyID)
	}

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
	byID := map[string]threadJSON{}
	for _, th := range doc.Threads {
		byID[th.ID] = th
	}
	finding := byID[findingID]
	if finding.Kind != "finding" || finding.State != "open" || finding.Severity != "blocking" || finding.Head != repo.featureSHA {
		t.Fatalf("finding = %+v", finding)
	}
	if finding.Anchor == nil || finding.Anchor.Path != "feature.txt" || !finding.Anchor.Current {
		t.Fatalf("finding anchor = %+v", finding.Anchor)
	}
	if len(finding.Replies) != 1 || finding.Replies[0].ID != replyID || finding.Replies[0].Head != repo.featureSHA {
		t.Fatalf("finding replies = %+v", finding.Replies)
	}
	plain := byID[commentID]
	if plain.Kind != "comment" || plain.State != "" || plain.Head != repo.featureSHA {
		t.Fatalf("plain comment = %+v", plain)
	}
	if _, ok := byID[replyID]; ok {
		t.Fatalf("reply leaked into top-level threads: %+v", doc.Threads)
	}

	// Resolve and reopen the finding; plain comments refuse resolution.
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
	wantCLIError(t, func() error {
		return cmdChange([]string{"comment", requestID, "-m", "bad", "--kind", "finding", "--severity", "urgent", "--no-push"})
	})
	wantCLIError(t, func() error {
		return cmdChange([]string{"comment", requestID, "-m", "bad", "--severity", "blocking", "--no-push"})
	})
	wantCLIError(t, func() error {
		return cmdChange([]string{"comment", requestID, "-m", "bad", "--reply-to", findingID, "--kind", "finding", "--no-push"})
	})
	wantCLIError(t, func() error {
		return cmdChange([]string{"comment", requestID, "-m", "bad", "--kind", "note", "--no-push"})
	})
	// Human-readable threads output also works.
	out, _ = mustCLI(t, func() error { return cmdChange([]string{"threads", requestID}) })
	if !strings.Contains(out, findingID) || !strings.Contains(out, "finding open") {
		t.Fatalf("human threads output = %q", out)
	}
	// Default severity for a finding is non-blocking.
	otherOut, _ := mustCLI(t, func() error {
		return cmdChange([]string{"comment", requestID, "-m", "Review", "--kind", "finding", "--no-push"})
	})
	doc = readThreads()
	for _, th := range doc.Threads {
		if th.ID == strings.TrimSpace(otherOut) && th.Severity != "non-blocking" {
			t.Fatalf("default severity = %+v", th)
		}
	}
}
