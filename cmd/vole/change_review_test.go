package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/core/git"
	"rodent.software/vole/metadata"
)

func cliRequestID(t *testing.T) string {
	t.Helper()
	out, _ := mustCLI(t, func() error { return cmdChange([]string{"list", "--format", "json"}) })
	var listed struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &listed); err != nil {
		t.Fatalf("list json: %v\n%s", err, out)
	}
	return listed.ID
}

func TestChangeReviewSubmitsWholeReviewInOneCommit(t *testing.T) {
	repo := newCLIRepo(t)
	_, _ = mustCLI(t, func() error {
		return cmdChange([]string{"new", "--title", "Add feature", "--base", "main", "--head", "feature", "-m", "body", "--no-push"})
	})
	requestID := cliRequestID(t)
	before := strings.TrimSpace(gitCLI(t, repo.dir, "rev-parse", "refs/heads/vole"))
	payload := `{
  "state": "changes_requested",
  "summary": "Review summary",
  "comments": [
    {"body": "Missing check", "path": "feature.txt", "line": 1},
    {"body": "Looks good", "path": "feature.txt", "line": 1}
  ]
}`
	file := filepath.Join(t.TempDir(), "review.json")
	if err := os.WriteFile(file, []byte(payload), 0o644); err != nil {
		t.Fatal(err)
	}
	out, errOut := mustCLI(t, func() error {
		return cmdChange([]string{"review", requestID, "-F", file, "--no-push"})
	})
	if !strings.Contains(errOut, "submitted review") {
		t.Fatalf("stderr = %q", errOut)
	}
	var result reviewOutput
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("review output JSON: %v\n%s", err, out)
	}
	if result.ReviewID == "" || result.ReviewState != "changes_requested" || result.Head != repo.featureSHA ||
		len(result.CommentIDs) != 2 || result.Comments[0].Path != "feature.txt" || result.Comments[0].Line != 1 {
		t.Fatalf("review output = %+v", result)
	}
	newCount := strings.TrimSpace(gitCLI(t, repo.dir, "rev-list", "--count", before+"..refs/heads/vole"))
	if newCount != "1" {
		t.Fatalf("review wrote %s commits, want 1", newCount)
	}
	stored, err := metadata.GetRequest(git.Open(filepath.Join(repo.dir, ".git")), requestID)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored.Reviews) != 1 || stored.Reviews[0].ID != result.ReviewID ||
		stored.Reviews[0].State != metadata.ReviewStateChangesRequested ||
		strings.TrimSpace(stored.Reviews[0].Body) != "Review summary" ||
		len(stored.Reviews[0].Comments) != 2 {
		t.Fatalf("stored request = %+v", stored)
	}

	// Reply and resolve in one review reply action.
	replyOut, _ := mustCLI(t, func() error {
		return cmdChange([]string{"review", "reply", requestID, result.CommentIDs[0], "-m", "Addressed", "--resolve", "--no-push"})
	})
	if !strings.Contains(replyOut, result.CommentIDs[0]) {
		// reply command prints only stderr; output may be empty. Check stored state instead.
	}
	stored, _ = metadata.GetRequest(git.Open(filepath.Join(repo.dir, ".git")), requestID)
	if ts := stored.Threads[result.CommentIDs[0]]; ts.State != metadata.ThreadResolved {
		t.Fatalf("thread state = %+v", ts)
	}
}

func TestChangeReviewValidatesBeforeWriting(t *testing.T) {
	repo := newCLIRepo(t)
	_, _ = mustCLI(t, func() error {
		return cmdChange([]string{"new", "--title", "Add feature", "--base", "main", "--head", "feature", "-m", "body", "--no-push"})
	})
	requestID := cliRequestID(t)
	before := strings.TrimSpace(gitCLI(t, repo.dir, "rev-parse", "refs/heads/vole"))
	wantCLIError(t, func() error {
		return cmdChange([]string{"review", requestID, "-m", `{"summary":"must not land"}`, "--format", "jsn", "--no-push"})
	})
	wantCLIError(t, func() error {
		return cmdChange([]string{"review", requestID, "--state", "bogus", "-m", "x", "--no-push"})
	})
	wantCLIError(t, func() error {
		return cmdChange([]string{"review", requestID, "-m", `{"summary":"x","commnts":[]}`, "--no-push"})
	})
	wantCLIError(t, func() error {
		return cmdChange([]string{"review", requestID, "-m", `{"summary":"x","comments":[{"body":"bad","path":"missing.txt","line":1}]}`, "--no-push"})
	})
	after := strings.TrimSpace(gitCLI(t, repo.dir, "rev-parse", "refs/heads/vole"))
	if after != before {
		t.Fatalf("invalid review moved ref: %s -> %s", before, after)
	}
}

func TestChangeReviewPreservesPayloadOrder(t *testing.T) {
	repo := newCLIRepo(t)
	_, _ = mustCLI(t, func() error {
		return cmdChange([]string{"new", "--title", "Add feature", "--base", "main", "--head", "feature", "-m", "body", "--no-push"})
	})
	requestID := cliRequestID(t)
	payload := `{"summary":"Summary","comments":[{"body":"first"},{"body":"second"},{"body":"third"}]}`
	out, _ := mustCLI(t, func() error {
		return cmdChange([]string{"review", requestID, "-m", payload, "--no-push"})
	})
	var result reviewOutput
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("review output: %v\n%s", err, out)
	}
	stored, err := metadata.GetRequest(git.Open(filepath.Join(repo.dir, ".git")), requestID)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range stored.Reviews[0].Comments {
		got = append(got, c.ID)
	}
	if strings.Join(got, ",") != strings.Join(result.CommentIDs, ",") {
		t.Fatalf("stored order = %v, want %v", got, result.CommentIDs)
	}
}

func TestChangeReviewSummaryOnlyAndTextOutput(t *testing.T) {
	_ = newCLIRepo(t)
	_, _ = mustCLI(t, func() error {
		return cmdChange([]string{"new", "--title", "Add feature", "--base", "main", "--head", "feature", "-m", "body", "--no-push"})
	})
	requestID := cliRequestID(t)
	out, _ := mustCLI(t, func() error {
		return cmdChange([]string{"review", requestID, "--state", "commented", "-m", "Looks good", "--format", "text", "--no-push"})
	})
	if strings.TrimSpace(out) == "" || strings.Contains(out, "{") {
		t.Fatalf("text output = %q", out)
	}
	_ = fmt.Sprintf("%s", out)
}

func TestChangeReviewApprovalAndWithdrawal(t *testing.T) {
	repo := newCLIRepo(t)
	g := git.Open(filepath.Join(repo.dir, ".git"))
	now := time.Now().UTC()
	req, err := metadata.NewRequest("Add feature", "body\n", "bob", "main", repo.featureSHA, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.CreateRequest(g, req, "bob"); err != nil {
		t.Fatal(err)
	}
	out, _ := mustCLI(t, func() error {
		return cmdChange([]string{"review", req.ID, "--state", "approved", "-m", "Looks good", "--no-push"})
	})
	var result reviewOutput
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("review output: %v\n%s", err, out)
	}
	stored, err := metadata.GetRequest(g, req.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored.Approvals) != 1 || stored.Approvals[0].Principal != "alice" ||
		stored.Approvals[0].Base != "main" || stored.Approvals[0].Head != repo.featureSHA {
		t.Fatalf("approval after approved review = %+v", stored.Approvals)
	}
	if stored.Reviews[0].Base != "main" || stored.Reviews[0].Head != repo.featureSHA {
		t.Fatalf("review target = base %q head %q", stored.Reviews[0].Base, stored.Reviews[0].Head)
	}

	// Requesting changes withdraws the approval and blocks the current target.
	_, _ = mustCLI(t, func() error {
		return cmdChange([]string{"review", req.ID, "--state", "changes_requested", "-m", "Please revise", "--no-push"})
	})
	stored, _ = metadata.GetRequest(g, req.ID)
	if len(stored.Approvals) != 0 {
		t.Fatalf("approval after changes_requested = %+v", stored.Approvals)
	}
	if active := stored.ActiveChangesRequested(); len(active) != 1 || active[0].Author != "alice" {
		t.Fatalf("active changes requested = %+v", active)
	}

	// A later dismissed review clears the block without restoring approval.
	_, _ = mustCLI(t, func() error {
		return cmdChange([]string{"review", req.ID, "--state", "dismissed", "-m", "Withdrawing", "--no-push"})
	})
	stored, _ = metadata.GetRequest(g, req.ID)
	if len(stored.ActiveChangesRequested()) != 0 || len(stored.Approvals) != 0 {
		t.Fatalf("state after dismissal = approvals %+v active %+v", stored.Approvals, stored.ActiveChangesRequested())
	}

	// The request author cannot approve their own request.
	selfReq, err := metadata.NewRequest("Self approval", "body\n", "alice", "main", repo.featureSHA, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.CreateRequest(g, selfReq, "alice"); err != nil {
		t.Fatal(err)
	}
	wantCLIError(t, func() error {
		return cmdChange([]string{"review", selfReq.ID, "--state", "approved", "-m", "Self", "--no-push"})
	})
}
