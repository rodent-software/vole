package client

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/core/git"
	"rodent.software/vole/metadata"
)

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

func initBranchRepo(t *testing.T) (string, *Branch, *git.Repo) {
	t.Helper()
	dir := t.TempDir()
	runGit(t, dir, "init", "-q", "-b", "main")
	runGit(t, dir, "config", "user.email", "alice@example.test")
	runGit(t, dir, "config", "user.name", "alice")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# Demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", "README.md")
	runGit(t, dir, "commit", "-qm", "init")
	runGit(t, dir, "branch", "vole")
	head := strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))
	gitDir, err := GitDirOf(dir)
	if err != nil {
		t.Fatal(err)
	}
	g := git.Open(gitDir)
	if err := g.UpdateRef("refs/heads/vole", head); err != nil {
		t.Fatal(err)
	}
	b, err := OpenBranch(gitDir, "origin", metadata.Ref, "alice")
	if err != nil {
		t.Fatal(err)
	}
	return dir, b, g
}

func TestBranchIssueOperationsAndResolvers(t *testing.T) {
	_, b, g := initBranchRepo(t)
	issues, err := b.Issues()
	if err != nil || len(issues) != 0 {
		t.Fatalf("empty Issues = %v, %v", issues, err)
	}
	if nums, err := b.Numbers(); err != nil || nums == nil {
		t.Fatalf("empty Numbers = %+v, %v", nums, err)
	}
	if _, err := b.ResolveIssueID(""); err == nil {
		t.Fatal("empty issue id accepted")
	}
	if _, err := b.ResolveIssueID("#1"); err == nil {
		t.Fatal("missing #1 accepted")
	}
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	iss, err := metadata.NewIssue("First issue", "body", "alice", []string{"bug"}, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.CreateIssue(g, iss, "alice"); err != nil {
		t.Fatal(err)
	}
	iss2, err := metadata.NewIssue("Second issue", "body", "alice", nil, nil, now.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.CreateIssue(g, iss2, "alice"); err != nil {
		t.Fatal(err)
	}
	issues, err = b.Issues()
	if err != nil || len(issues) != 2 {
		t.Fatalf("Issues = %v, %v", issues, err)
	}
	if got, err := b.ResolveIssueID("#1"); err != nil || got != iss.ID {
		t.Fatalf("ResolveIssueID #1 = %q, %v", got, err)
	}
	if got, err := b.ResolveIssueID(iss.ID[:8]); err != nil || got != iss.ID {
		t.Fatalf("ResolveIssueID prefix = %q, %v", got, err)
	}
	if _, err := b.ResolveIssueID("ZZZZ"); err == nil {
		t.Fatal("missing prefix accepted")
	}
	// Ambiguous prefix: create the two issues and use their shared first character
	// only when it actually collides.
	if len(iss.ID) > 0 && len(iss2.ID) > 0 && strings.HasPrefix(iss.ID, iss2.ID[:1]) {
		// Both ULIDs share a timestamp prefix; using the timestamp portion is
		// ambiguous for two issues created in the same second.
		prefix := iss.ID[:6]
		if strings.HasPrefix(iss2.ID, prefix) {
			if _, err := b.ResolveIssueID(prefix); err == nil {
				t.Fatalf("ambiguous prefix %q was accepted", prefix)
			}
		}
	}
	// A change request is not an issue.
	req, err := metadata.NewRequest("Change", "body", "alice", "main", strings.Repeat("a", 40), now)
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.CreateRequest(g, req, "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ResolveIssueID("#" + "3"); err == nil {
		t.Fatal("request number resolved as an issue")
	}
	if _, err := b.ResolveIssueID(req.ID[:6]); err == nil {
		t.Fatal("request id resolved as an issue")
	}

	// Comments and their resolver.
	cm, err := metadata.NewIssueComment("comment body", "alice", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.AddIssueComment(g, iss.ID, cm, "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ResolveCommentID(iss.ID, ""); err == nil {
		t.Fatal("empty comment id accepted")
	}
	if got, err := b.ResolveCommentID(iss.ID, cm.ID[:8]); err != nil || got != cm.ID {
		t.Fatalf("ResolveCommentID prefix = %q, %v", got, err)
	}
	if _, err := b.ResolveCommentID(iss.ID, "ZZZZ"); err == nil {
		t.Fatal("missing comment accepted")
	}
	if _, err := b.ResolveCommentID(iss2.ID, cm.ID[:8]); err == nil {
		t.Fatal("comment found on wrong issue")
	}
	if _, err := b.ResolveCommentID("missing", cm.ID); err == nil {
		t.Fatal("ResolveCommentID accepted missing issue")
	}

	// ApplyIssue mutates and commits, and a no-op update returns nil.
	updated, err := b.ApplyIssue(iss.ID, func(i *metadata.Issue) error {
		i.Title = "Renamed"
		return nil
	}, "alice", true)
	if err != nil || updated == nil || updated.Title != "Renamed" {
		t.Fatalf("ApplyIssue = %+v, %v", updated, err)
	}
	noChange, err := b.ApplyIssue(iss.ID, func(i *metadata.Issue) error { return metadata.ErrNoChange }, "alice", true)
	if err != nil || noChange != nil {
		t.Fatalf("ApplyIssue no-op = %+v, %v", noChange, err)
	}
	if _, err := b.ApplyIssue(iss.ID, func(i *metadata.Issue) error { return errors.New("bad mutate") }, "alice", true); err == nil {
		t.Fatal("ApplyIssue accepted mutation error")
	}
	closed, err := b.SetIssueState(iss.ID, "closed", "alice", true)
	if err != nil || closed == nil || closed.State != "closed" {
		t.Fatalf("SetIssueState = %+v, %v", closed, err)
	}
	same, err := b.SetIssueState(iss.ID, "closed", "alice", true)
	if err != nil || same != nil {
		t.Fatalf("SetIssueState no-op = %+v, %v", same, err)
	}
	if _, err := b.SetIssueState("missing", "closed", "alice", true); err == nil {
		t.Fatal("SetIssueState accepted missing issue")
	}
}

func TestBranchFetchPushAndNewBranch(t *testing.T) {
	dir, b, g := initBranchRepo(t)
	// No remote named origin: Fetch is a no-op and CommitAndPush says it committed
	// locally.
	if err := b.Fetch(); err != nil {
		t.Fatalf("Fetch without remote = %v", err)
	}
	if got := b.RepoName(); got != "" {
		t.Fatalf("RepoName without remote = %q", got)
	}
	iss, err := metadata.NewIssue("Local", "body", "alice", nil, nil, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.CreateIssue(g, iss, "alice"); err != nil {
		t.Fatal(err)
	}
	if err := b.CommitAndPush(false, func() error { return nil }); err != nil {
		t.Fatalf("CommitAndPush without remote = %v", err)
	}
	if err := b.CommitAndPush(true, func() error { return nil }); err != nil {
		t.Fatalf("CommitAndPush noPush = %v", err)
	}

	// Remote named origin pointing at a bare repository: fetch and push work.
	bare := filepath.Join(t.TempDir(), "demo.git")
	runGit(t, "", "init", "--bare", "-q", bare)
	runGit(t, dir, "remote", "add", "origin", bare)
	runGit(t, dir, "push", "-q", "origin", "refs/heads/vole:refs/heads/vole")
	if err := b.Fetch(); err != nil {
		t.Fatalf("Fetch local remote = %v", err)
	}
	if got := b.RepoName(); runtime.GOOS != "windows" && got != "" {
		// A local path is not an SSH target, so RepoName stays empty.
		t.Fatalf("RepoName local remote = %q", got)
	}
	if err := b.CommitAndPush(false, func() error { return nil }); err != nil {
		t.Fatalf("CommitAndPush local remote = %v", err)
	}
	runGit(t, dir, "remote", "set-url", "origin", "ssh://git@127.0.0.1:1/demo.git")
	if got := b.RepoName(); got != "demo" {
		t.Fatalf("RepoName ssh remote = %q", got)
	}
	if err := b.Fetch(); err == nil {
		t.Fatal("Fetch unreachable ssh remote succeeded")
	}

	// isLostRace recognises the retryable forms and not policy errors.
	for _, msg := range []string{"non-fast-forward", "fetch first", "cannot lock ref", "reference already exists", "Updates were rejected"} {
		if !isLostRace(errors.New("push failed: " + msg)) {
			t.Errorf("isLostRace(%q) = false", msg)
		}
	}
	if isLostRace(errors.New("pre-receive hook declined")) {
		t.Fatal("policy refusal was treated as a lost race")
	}

	// NewBranch refuses when the metadata branch is the checked-out branch.
	oldWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(oldWD) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "checkout", "-q", "vole")
	if _, err := NewBranch("origin", metadata.Ref); err == nil || !strings.Contains(err.Error(), "checked out") {
		t.Fatalf("NewBranch on current metadata branch = %v", err)
	}
	runGit(t, dir, "checkout", "-q", "main")
	if branch, err := NewBranch("origin", metadata.Ref); err != nil || branch == nil {
		t.Fatalf("NewBranch on main = %+v, %v", branch, err)
	}
}
