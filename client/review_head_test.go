package client

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/core/git"
	"rodent.software/vole/metadata"
)

func reviewFixture(t *testing.T) (*Branch, *git.Repo, *metadata.Request, string) {
	t.Helper()
	dir, b, g := initBranchRepo(t)
	base := strings.TrimSpace(runGit(t, dir, "rev-parse", "refs/heads/main"))
	if err := g.UpdateRef("refs/heads/feature", base); err != nil {
		t.Fatal(err)
	}
	head, err := git.CommitFiles(g, "refs/heads/feature", func(files map[string][]byte) error {
		files["file.txt"] = []byte("one\ntwo\nthree\n")
		return nil
	}, "feature", "alice")
	if err != nil {
		t.Fatal(err)
	}
	req, err := metadata.NewRequest("Feature", "body", "alice", "main", head, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	req.HeadRef = "feature"
	if err := metadata.CreateRequest(g, req, "alice"); err != nil {
		t.Fatal(err)
	}
	return b, g, req, head
}

func TestRequestCommentResolverAndReviewHelpers(t *testing.T) {
	b, g, req, head := reviewFixture(t)
	_ = head
	cm, err := metadata.NewRequestComment("looks good", "alice", time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.AddRequestComment(g, req.ID, cm, "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveRequestCommentID(b, req.ID, ""); err == nil {
		t.Fatal("empty request comment id accepted")
	}
	if got, err := ResolveRequestCommentID(b, req.ID, cm.ID[:8]); err != nil || got != cm.ID {
		t.Fatalf("ResolveRequestCommentID prefix = %q, %v", got, err)
	}
	if _, err := ResolveRequestCommentID(b, req.ID, "ZZZZ"); err == nil {
		t.Fatal("missing request comment accepted")
	}
	if _, err := ResolveRequestCommentID(b, "missing", cm.ID); err == nil {
		t.Fatal("request comment for missing request accepted")
	}

	if got := MergeLine(b, req); !strings.Contains(got, "clean against main") {
		t.Fatalf("MergeLine clean = %q", got)
	}
	closed := *req
	closed.State = "closed"
	if got := MergeLine(b, &closed); got != "" {
		t.Fatalf("MergeLine closed = %q", got)
	}
	missing := *req
	missing.Head = strings.Repeat("f", 40)
	if got := MergeLine(b, &missing); !strings.Contains(got, "cannot check") {
		t.Fatalf("MergeLine missing head = %q", got)
	}
	badBase := *req
	badBase.Base = "missing-base"
	if got := MergeLine(b, &badBase); got != "" {
		t.Fatalf("MergeLine missing base = %q", got)
	}

	if _, err := AnchorFor(b, req, "file.txt", 2, "sideways"); err == nil {
		t.Fatal("AnchorFor bad side accepted")
	}
	if _, err := AnchorFor(b, &missing, "file.txt", 2, "new"); err == nil || !strings.Contains(err.Error(), "not in this clone") {
		t.Fatalf("AnchorFor missing head = %v", err)
	}
	if _, err := AnchorFor(b, req, "missing.txt", 2, "new"); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("AnchorFor missing path = %v", err)
	}
	if _, err := AnchorFor(b, req, "file.txt", 99, "new"); err == nil || !strings.Contains(err.Error(), "past the end") {
		t.Fatalf("AnchorFor line past end = %v", err)
	}
	anchor, err := AnchorFor(b, req, "file.txt", 2, "new")
	if err != nil || anchor.Path != "file.txt" || anchor.Line != 2 || anchor.Side != "new" || anchor.Blob == "" {
		t.Fatalf("AnchorFor new = %+v, %v", anchor, err)
	}
	oldAnchor, err := AnchorFor(b, req, "README.md", 1, "old")
	if err != nil || oldAnchor.Side != "old" || oldAnchor.Blob == "" {
		t.Fatalf("AnchorFor old = %+v, %v", oldAnchor, err)
	}
	noBase := *req
	noBase.Base = "missing-base"
	if _, err := AnchorFor(b, &noBase, "README.md", 1, "old"); err == nil || !strings.Contains(err.Error(), "cannot find missing-base") {
		t.Fatalf("AnchorFor old missing base = %v", err)
	}
	if _, err := AnchorFor(b, req, "file.txt", 1, "old"); err == nil {
		t.Fatal("AnchorFor old of a file not in base succeeded")
	}

	if NothingToReview(b, "", head) || NothingToReview(b, "main", "") {
		t.Fatal("NothingToReview accepted an empty argument")
	}
	if NothingToReview(b, "main", head) {
		t.Fatalf("feature head %s should not be contained in main", head)
	}
	tip, err := b.Repo.RevParse("refs/heads/main")
	if err != nil {
		t.Fatal(err)
	}
	if !NothingToReview(b, "main", tip) {
		t.Fatal("base tip not reported as nothing to review")
	}
	if err := b.Repo.UpdateRef("refs/heads/merged", tip); err != nil {
		t.Fatal(err)
	}
	if !NothingToReview(b, "main", tip) {
		t.Fatal("base tip not reported as nothing to review")
	}
	if !NothingToReview(b, "feature", head) {
		t.Fatal("head against its own branch was not already contained")
	}
}

func TestResolveHeadAndRemoteBranches(t *testing.T) {
	b, g, _, featureHead := reviewFixture(t)
	head, err := ResolveHead(b, "feature", true)
	if err != nil || head.SHA != featureHead || head.Branch != "feature" || !head.LocalOnly {
		t.Fatalf("ResolveHead local-only = %+v, %v", head, err)
	}
	if _, err := ResolveHead(b, "feature", false); err == nil {
		t.Fatal("ResolveHead online without remote succeeded")
	}
	mainTip, err := b.Repo.RevParse("refs/heads/main")
	if err != nil {
		t.Fatal(err)
	}
	if head, err := ResolveHead(b, mainTip, true); err != nil || head.SHA != mainTip || head.Branch != "" {
		t.Fatalf("ResolveHead SHA = %+v, %v", head, err)
	}
	if _, err := ResolveHead(b, "no-such-rev", true); err == nil {
		t.Fatal("ResolveHead accepted a missing revision")
	}
	if _, err := ResolveHead(b, "", true); err != nil {
		t.Fatalf("ResolveHead default HEAD = %v", err)
	}
	bare := filepath.Join(t.TempDir(), "demo.git")
	runGit(t, "", "init", "--bare", "-q", bare)
	oldWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(oldWD) })
	if err := os.Chdir(filepath.Dir(b.Repo.Dir)); err != nil {
		t.Fatal(err)
	}
	runGit(t, filepath.Dir(b.Repo.Dir), "remote", "add", "origin", bare)
	runGit(t, filepath.Dir(b.Repo.Dir), "push", "-q", "origin", "refs/heads/main:refs/heads/main", "refs/heads/feature:refs/heads/feature")
	head, err = ResolveHead(b, "feature", false)
	if err != nil || head.SHA != featureHead || head.Branch != "feature" || head.LocalOnly || head.Stale {
		t.Fatalf("ResolveHead with remote = %+v, %v", head, err)
	}
	newHead, err := git.CommitFiles(g, "refs/heads/feature", func(files map[string][]byte) error {
		files["local.txt"] = []byte("local\n")
		return nil
	}, "local change", "alice")
	if err != nil {
		t.Fatal(err)
	}
	head, err = ResolveHead(b, "feature", false)
	if err != nil || head.SHA != featureHead || !head.Stale || newHead == featureHead {
		t.Fatalf("ResolveHead stale = %+v, %v", head, err)
	}
	head, err = ResolveHead(b, "feature", true)
	if err != nil || head.SHA != featureHead || !head.Stale {
		t.Fatalf("ResolveHead stale offline = %+v, %v", head, err)
	}
	if !NothingToReview(b, "feature", featureHead) {
		t.Fatal("feature tip was not contained in its own remote branch")
	}
	if NothingToReview(b, "main", featureHead) {
		t.Fatal("feature head was reported as already in main")
	}
}

func TestChannelCommandAndMergeHelpers(t *testing.T) {
	_, _, req, _ := reviewFixture(t)
	host, port, command, err := channelCommand("", "ssh://git@example.test:2222/demo.git", "set", "stable", "v1.0.0")
	if err != nil || host != "git@example.test" || port != "2222" || !strings.Contains(command, "vole-channel set /demo.git stable v1.0.0") {
		t.Fatalf("channelCommand = %q %q %q %v", host, port, command, err)
	}
	if _, _, _, err := channelCommand("", "not-a-remote", "list"); err == nil {
		t.Fatal("channelCommand accepted a non-remote")
	}
	if _, _, _, err := channelCommand("", "ssh://git@example.test", "list"); err == nil {
		t.Fatal("channelCommand accepted a remote with no repo path")
	}
	if _, err := MergeChange("", "not-a-remote", req.ID); err == nil {
		t.Fatal("MergeChange accepted a bad remote")
	}
	if _, err := MergeChange("", "ssh://git@example.test", req.ID); err == nil {
		t.Fatal("MergeChange accepted a remote with no repo path")
	}
	if _, _, _, err := runCommand("", "ssh://git@example.test/demo.git", "not-an-id", "vole-run-show"); err == nil {
		t.Fatal("runCommand accepted an invalid run id")
	}
	if _, _, _, err := runCommand("", "bad-remote", strings.Repeat("A", 26), "vole-run-show"); err == nil {
		t.Fatal("runCommand accepted a bad remote")
	}
	if _, err := ListRuns("", "ssh://git@example.test", "", "", "", 5); err == nil {
		t.Fatal("ListRuns accepted a remote with no repo path")
	}
	if _, err := ShowRun("", "ssh://git@127.0.0.1:1/demo.git", strings.Repeat("A", 26)); err == nil {
		t.Fatal("ShowRun unexpectedly succeeded")
	}
	if err := StreamRunLog("", "ssh://git@127.0.0.1:1/demo.git", strings.Repeat("A", 26), 0, 0, os.Stdout); err == nil {
		t.Fatal("StreamRunLog unexpectedly succeeded")
	}
}
