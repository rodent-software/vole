package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rodent.software/vole/core/git"
	"rodent.software/vole/metadata"
)

func TestChangeReviewBatchWritesOneCommitAndReportsIDs(t *testing.T) {
	repo := newCLIRepo(t)
	_, _ = mustCLI(t, func() error {
		return cmdChange([]string{"new", "--title", "Add feature", "--base", "main", "--head", "feature", "-m", "body", "--no-push"})
	})
	// Find the request id from list json.
	out, _ := mustCLI(t, func() error { return cmdChange([]string{"list", "--format", "json"}) })
	var listed struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &listed); err != nil {
		t.Fatalf("list json: %v\n%s", err, out)
	}
	requestID := listed.ID
	findingOut, _ := mustCLI(t, func() error {
		return cmdChange([]string{"comment", requestID, "-m", "Existing finding", "--kind", "finding", "--path", "feature.txt", "--line", "1", "--no-push"})
	})
	existingFinding := strings.TrimSpace(findingOut)
	if existingFinding == "" {
		t.Fatal("finding id empty")
	}
	before := strings.TrimSpace(gitCLI(t, repo.dir, "rev-parse", "refs/heads/vole"))

	payload := fmt.Sprintf(`{
  "summary": "Review summary",
  "comments": [
    {"body": "Missing check", "kind": "finding", "path": "feature.txt", "line": 1},
    {"body": "Looks good", "path": "feature.txt", "line": 1}
  ],
  "replies": [
    {"reply_to": %q, "body": "Addressed", "resolve": true}
  ]
}`, existingFinding)
	file := filepath.Join(t.TempDir(), "review.json")
	if err := os.WriteFile(file, []byte(payload), 0o644); err != nil {
		t.Fatal(err)
	}
	out, errOut := mustCLI(t, func() error {
		return cmdChange([]string{"comment", requestID, "--batch", "-F", file, "--no-push"})
	})
	if !strings.Contains(errOut, "posted review") {
		t.Fatalf("stderr = %q", errOut)
	}
	var result reviewOutput
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("review output JSON: %v\n%s", err, out)
	}
	if result.ChangeRequest != requestID || result.SummaryID == "" || len(result.CommentIDs) != 2 ||
		len(result.ReplyIDs) != 1 || len(result.IDs) != 4 {
		t.Fatalf("review output = %+v", result)
	}
	if len(result.Resolved) != 1 || result.Resolved[0] != existingFinding {
		t.Fatalf("resolved = %v, want %q", result.Resolved, existingFinding)
	}
	if result.Comments[0].Kind != "finding" || result.Comments[0].Path != "feature.txt" ||
		result.Comments[0].Line != 1 || result.Comments[0].Blob == "" {
		t.Fatalf("finding anchor = %+v", result.Comments[0])
	}
	if result.Comments[1].Kind != "comment" {
		t.Fatalf("plain comment = %+v", result.Comments[1])
	}
	if result.Replies[0].ReplyTo != existingFinding {
		t.Fatalf("reply = %+v", result.Replies[0])
	}
	newCount := strings.TrimSpace(gitCLI(t, repo.dir, "rev-list", "--count", before+"..refs/heads/vole"))
	if newCount != "1" {
		t.Fatalf("review batch wrote %s commits, want 1", newCount)
	}

	// Threads report the new finding open and the existing one resolved by reply.
	out, _ = mustCLI(t, func() error { return cmdChange([]string{"threads", requestID, "--format", "json"}) })
	var threads threadsDocument
	if err := json.Unmarshal([]byte(out), &threads); err != nil {
		t.Fatalf("threads json: %v\n%s", err, out)
	}
	states := map[string]string{}
	for _, th := range threads.Threads {
		states[th.ID] = th.State
	}
	if states[existingFinding] != "resolved" {
		t.Fatalf("existing finding state = %q", states[existingFinding])
	}
	if states[result.CommentIDs[0]] != "open" {
		t.Fatalf("new finding state = %q", states[result.CommentIDs[0]])
	}
}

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

func TestChangeReviewValidatesFormatBeforeWriting(t *testing.T) {
	repo := newCLIRepo(t)
	_, _ = mustCLI(t, func() error {
		return cmdChange([]string{"new", "--title", "Add feature", "--base", "main", "--head", "feature", "-m", "body", "--no-push"})
	})
	requestID := cliRequestID(t)
	before := strings.TrimSpace(gitCLI(t, repo.dir, "rev-parse", "refs/heads/vole"))
	wantCLIError(t, func() error {
		return cmdChange([]string{"comment", requestID, "--batch", "-m", `{"summary":"must not land"}`, "--format", "jsn", "--no-push"})
	})
	after := strings.TrimSpace(gitCLI(t, repo.dir, "rev-parse", "refs/heads/vole"))
	if after != before {
		t.Fatalf("invalid format moved ref: %s -> %s", before, after)
	}
}

func TestChangeCommentBatchRejectsSingleCommentFlags(t *testing.T) {
	repo := newCLIRepo(t)
	_, _ = mustCLI(t, func() error {
		return cmdChange([]string{"new", "--title", "Add feature", "--base", "main", "--head", "feature", "-m", "body", "--no-push"})
	})
	requestID := cliRequestID(t)
	before := strings.TrimSpace(gitCLI(t, repo.dir, "rev-parse", "refs/heads/vole"))
	for _, extra := range [][]string{
		{"--kind", "finding"},
		{"--path", "feature.txt", "--line", "1"},
		{"--side", "old"},
		{"--reply-to", requestID},
		{"--attach", filepath.Join(t.TempDir(), "missing.png")},
	} {
		args := append([]string{"comment", requestID, "--batch", "-m", `{"summary":"must not land"}`, "--no-push"}, extra...)
		wantCLIError(t, func() error { return cmdChange(args) })
	}
	after := strings.TrimSpace(gitCLI(t, repo.dir, "rev-parse", "refs/heads/vole"))
	if after != before {
		t.Fatalf("rejected batch moved ref: %s -> %s", before, after)
	}
}

func TestChangeReviewRejectsUnknownPayloadFields(t *testing.T) {
	repo := newCLIRepo(t)
	_, _ = mustCLI(t, func() error {
		return cmdChange([]string{"new", "--title", "Add feature", "--base", "main", "--head", "feature", "-m", "body", "--no-push"})
	})
	requestID := cliRequestID(t)
	before := strings.TrimSpace(gitCLI(t, repo.dir, "rev-parse", "refs/heads/vole"))
	for _, payload := range []string{
		`{"summary":"x","commnts":[]}`,
		`{"replies":[{"body":"x","reply_to":"01M5JR2JK29KKMAA1T9MDNTR99","resolved":true}]}`,
		"summary: x\nextra: true\n",
	} {
		args := []string{"comment", requestID, "--batch", "-m", payload, "--no-push"}
		wantCLIError(t, func() error { return cmdChange(args) })
	}
	after := strings.TrimSpace(gitCLI(t, repo.dir, "rev-parse", "refs/heads/vole"))
	if after != before {
		t.Fatalf("rejected payload moved ref: %s -> %s", before, after)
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
		return cmdChange([]string{"comment", requestID, "--batch", "-m", payload, "--no-push"})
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
	for _, c := range stored.Comments {
		got = append(got, c.ID)
	}
	if strings.Join(got, ",") != strings.Join(result.IDs, ",") {
		t.Fatalf("stored order = %v, want %v", got, result.IDs)
	}
}

func TestChangeReviewBatchRejectedLeavesNoPartialCommit(t *testing.T) {
	repo := newCLIRepo(t)
	_, _ = mustCLI(t, func() error {
		return cmdChange([]string{"new", "--title", "Add feature", "--base", "main", "--head", "feature", "-m", "body", "--no-push"})
	})
	out, _ := mustCLI(t, func() error { return cmdChange([]string{"list", "--format", "json"}) })
	var listed struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &listed); err != nil {
		t.Fatal(err)
	}
	requestID := listed.ID
	before := strings.TrimSpace(gitCLI(t, repo.dir, "rev-parse", "refs/heads/vole"))

	payload := `{
  "summary": "Summary that must not land",
  "comments": [
    {"body": "Valid comment", "path": "feature.txt", "line": 1},
    {"body": "Bad anchor", "path": "missing.txt", "line": 1}
  ]
}`
	file := filepath.Join(t.TempDir(), "review.json")
	if err := os.WriteFile(file, []byte(payload), 0o644); err != nil {
		t.Fatal(err)
	}
	wantCLIError(t, func() error {
		return cmdChange([]string{"comment", requestID, "--batch", "-F", file, "--no-push"})
	})
	after := strings.TrimSpace(gitCLI(t, repo.dir, "rev-parse", "refs/heads/vole"))
	if after != before {
		t.Fatalf("rejected batch moved ref: %s -> %s", before, after)
	}

	// A batch on `change comment` supports text output.
	good := `{"comments":[{"body":"One more","path":"feature.txt","line":1}]}`
	out, _ = mustCLI(t, func() error {
		return cmdChange([]string{"comment", requestID, "--batch", "-m", good, "--format", "text", "--no-push"})
	})
	if strings.TrimSpace(out) == "" || strings.Contains(out, "{") {
		t.Fatalf("text output = %q", out)
	}
}
