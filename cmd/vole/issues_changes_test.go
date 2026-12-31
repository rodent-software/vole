package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func gitCLI(t *testing.T, dir string, args ...string) string {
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

type cliRepo struct {
	dir        string
	mainSHA    string
	featureSHA string
}

func newCLIRepo(t *testing.T) *cliRepo {
	t.Helper()
	dir := t.TempDir()
	gitCLI(t, dir, "init", "-q", "-b", "main")
	gitCLI(t, dir, "config", "user.email", "alice@example.test")
	gitCLI(t, dir, "config", "user.name", "alice")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# Demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitCLI(t, dir, "add", "README.md")
	gitCLI(t, dir, "commit", "-qm", "initial")
	mainSHA := strings.TrimSpace(gitCLI(t, dir, "rev-parse", "HEAD"))
	gitCLI(t, dir, "update-ref", "refs/heads/vole", mainSHA)
	gitCLI(t, dir, "checkout", "-q", "-b", "feature")
	if err := os.WriteFile(filepath.Join(dir, "feature.txt"), []byte("feature\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitCLI(t, dir, "add", "feature.txt")
	gitCLI(t, dir, "commit", "-qm", "feature")
	featureSHA := strings.TrimSpace(gitCLI(t, dir, "rev-parse", "HEAD"))
	gitCLI(t, dir, "checkout", "-q", "main")
	gitCLI(t, dir, "remote", "add", "origin", "ssh://git@example.test/demo.git")
	ssh := filepath.Join(t.TempDir(), "fake-ssh")
	script := "#!/bin/sh\nfor a in \"$@\"; do\n  case \"$a\" in\n    vole-whoami) printf 'alice\\thttps://forge.example\\n'; exit 0 ;;\n  esac\ndone\nexit 1\n"
	if err := os.WriteFile(ssh, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_SSH_COMMAND", ssh)
	oldWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(oldWD) })
	return &cliRepo{dir: dir, mainSHA: mainSHA, featureSHA: featureSHA}
}

func captureCommand(t *testing.T, fn func() error) (string, string, error) {
	t.Helper()
	oldOut, oldErr := os.Stdout, os.Stderr
	outFile, err := os.CreateTemp(t.TempDir(), "cli-out-*")
	if err != nil {
		t.Fatal(err)
	}
	errFile, err := os.CreateTemp(t.TempDir(), "cli-err-*")
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout, os.Stderr = outFile, errFile
	runErr := fn()
	os.Stdout, os.Stderr = oldOut, oldErr
	if err := outFile.Close(); err != nil {
		t.Fatal(err)
	}
	if err := errFile.Close(); err != nil {
		t.Fatal(err)
	}
	out, err := os.ReadFile(outFile.Name())
	if err != nil {
		t.Fatal(err)
	}
	errOut, err := os.ReadFile(errFile.Name())
	if err != nil {
		t.Fatal(err)
	}
	return string(out), string(errOut), runErr
}

func mustCLI(t *testing.T, fn func() error) (string, string) {
	t.Helper()
	out, errOut, err := captureCommand(t, fn)
	if err != nil {
		t.Fatalf("command failed: %v\nstdout=%q\nstderr=%q", err, out, errOut)
	}
	return out, errOut
}

func wantCLIError(t *testing.T, fn func() error) {
	t.Helper()
	if _, _, err := captureCommand(t, fn); err == nil {
		t.Fatal("command succeeded, want error")
	}
}

func TestIssueCommandsLocalFlow(t *testing.T) {
	_ = newCLIRepo(t)
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"no subcommand", nil},
		{"help", []string{"help"}},
		{"unknown subcommand", []string{"bogus"}},
		{"unknown flag", []string{"list", "--bogus"}},
		{"new missing title", []string{"new"}},
		{"new extra arg", []string{"new", "extra"}},
		{"new missing body value", []string{"new", "--title", "x", "-m"}},
		{"comment unknown id", []string{"comment", "#999", "-m", "x"}},
		{"edit missing changes", []string{"edit", "#1"}},
		{"assign missing", []string{"assign", "#1"}},
		{"attach missing file", []string{"attach", "#1", filepath.Join(t.TempDir(), "missing")}},
		{"show missing", []string{"show", "#999"}},
		{"list bad state", []string{"list", "--state", "bogus"}},
	} {
		out, errOut, err := captureCommand(t, func() error { return cmdIssue(tc.args) })
		_ = out
		_ = errOut
		switch tc.name {
		case "help":
			if err != nil {
				t.Errorf("help failed: %v", err)
			}
		case "new missing body value":
			// The flag parser rejects a missing value before any usage check.
			if err == nil {
				t.Errorf("%s unexpectedly succeeded", tc.name)
			}
		default:
			if err == nil {
				t.Errorf("%s unexpectedly succeeded", tc.name)
			}
		}
	}

	out, errOut := mustCLI(t, func() error {
		return cmdIssue([]string{"new", "--title", "First issue", "-m", "body text", "-l", "bug", "-a", "alice", "--no-push"})
	})
	parts := strings.Split(strings.TrimSpace(out), "\t")
	if len(parts) < 2 || parts[1] != "First issue" || !strings.Contains(errOut, "committed locally") {
		t.Fatalf("issue new = %q / %q", out, errOut)
	}
	issueID := parts[0]
	out, _ = mustCLI(t, func() error { return cmdIssue([]string{"show", issueID}) })
	if !strings.Contains(out, "First issue") {
		t.Fatalf("issue show = %q", out)
	}
	out, _ = mustCLI(t, func() error { return cmdIssue([]string{"list", "--format", "%(number) %(id) %(title)"}) })
	if !strings.Contains(out, "#1") || !strings.Contains(out, "First issue") {
		t.Fatalf("issue list = %q", out)
	}
	out, _ = mustCLI(t, func() error { return cmdIssue([]string{"list", "--state", "all"}) })
	if !strings.Contains(out, "#1") || !strings.Contains(out, "First issue") {
		t.Fatalf("issue list all = %q", out)
	}
	// Comments: add, edit, delete, reply error, attachments error.
	out, errOut = mustCLI(t, func() error {
		return cmdIssue([]string{"comment", issueID, "-m", "a comment", "--no-push"})
	})
	commentID := strings.TrimSpace(out)
	if commentID == "" || !strings.Contains(errOut, "commented on") {
		t.Fatalf("issue comment = %q / %q", out, errOut)
	}
	mustCLI(t, func() error {
		return cmdIssue([]string{"edit-comment", issueID, commentID, "-m", "edited", "--no-push"})
	})
	mustCLI(t, func() error {
		return cmdIssue([]string{"comment", issueID, "-m", "reply", "--reply-to", commentID, "--no-push"})
	})
	wantCLIError(t, func() error {
		return cmdIssue([]string{"comment", issueID, "-m", "reply", "--reply-to", "missing", "--no-push"})
	})
	mustCLI(t, func() error {
		return cmdIssue([]string{"rm-comment", issueID, commentID, "--no-push"})
	})
	wantCLIError(t, func() error {
		return cmdIssue([]string{"comment", issueID, "--no-push"})
	})
	wantCLIError(t, func() error {
		return cmdIssue([]string{"edit-comment", issueID, "--no-push"})
	})
	wantCLIError(t, func() error {
		return cmdIssue([]string{"rm-comment", issueID, "--no-push"})
	})
	wantCLIError(t, func() error {
		return cmdIssue([]string{"rm-comment", issueID, "missing", "--no-push"})
	})

	// Assign/unassign, labels/body/title edit, state close/reopen.
	out, _ = mustCLI(t, func() error {
		return cmdIssue([]string{"assign", issueID, "bob", "--no-push"})
	})
	if !strings.Contains(out, "bob") {
		t.Fatalf("issue assign = %q", out)
	}
	mustCLI(t, func() error {
		return cmdIssue([]string{"assign", issueID, "bob", "--no-push"})
	})
	if _, errOut, err := captureCommand(t, func() error {
		return cmdIssue([]string{"unassign", issueID, "bob", "--no-push"})
	}); err != nil || errOut == "" {
		t.Fatalf("issue unassign = %v %q", err, errOut)
	}
	wantCLIError(t, func() error {
		return cmdIssue([]string{"assign", issueID, "--no-push"})
	})
	wantCLIError(t, func() error {
		return cmdIssue([]string{"unassign", issueID, "--no-push"})
	})
	mustCLI(t, func() error {
		return cmdIssue([]string{"edit", issueID, "--title", "Edited title", "-m", "new body", "-l", "docs", "-a", "bob", "--unassign", "alice", "--no-push"})
	})
	wantCLIError(t, func() error {
		return cmdIssue([]string{"edit", issueID, "--title", " ", "--no-push"})
	})
	wantCLIError(t, func() error {
		return cmdIssue([]string{"edit", issueID, "-l", ",", "--no-push"})
	})
	wantCLIError(t, func() error {
		return cmdIssue([]string{"edit", issueID, "--attach", filepath.Join(t.TempDir(), "missing"), "--no-push"})
	})
	wantCLIError(t, func() error {
		return cmdIssue([]string{"edit", "badid", "--title", "x", "--no-push"})
	})
	wantCLIError(t, func() error {
		return cmdIssue([]string{"edit", issueID, "--no-push"})
	})
	mustCLI(t, func() error { return cmdIssue([]string{"close", issueID, "--no-push"}) })
	mustCLI(t, func() error { return cmdIssue([]string{"reopen", issueID, "--no-push"}) })
	wantCLIError(t, func() error { return cmdIssue([]string{"close", "--no-push"}) })
	wantCLIError(t, func() error { return cmdIssue([]string{"close", "missing", "--no-push"}) })
	out, _ = mustCLI(t, func() error { return cmdIssue([]string{"list", "--state", "closed"}) })
	if strings.TrimSpace(out) != "" {
		t.Fatalf("closed issues after reopen = %q", out)
	}
	// Attachment validation: missing path and missing issue.
	wantCLIError(t, func() error {
		return cmdIssue([]string{"attach", issueID, filepath.Join(t.TempDir(), "missing")})
	})
	wantCLIError(t, func() error {
		return cmdIssue([]string{"attach", "missing", filepath.Join(t.TempDir(), "missing")})
	})
	wantCLIError(t, func() error {
		return cmdIssue([]string{"new", "--title", "x", "--attach", filepath.Join(t.TempDir(), "missing"), "--no-push"})
	})
	wantCLIError(t, func() error {
		return cmdIssue([]string{"comment", issueID, "-m", "x", "--attach", filepath.Join(t.TempDir(), "missing"), "--no-push"})
	})
}

func TestChangeCommandsLocalFlow(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake whoami transport is a POSIX shell script")
	}
	repo := newCLIRepo(t)
	for _, tc := range [][]string{
		nil,
		{"help"},
		{"bogus"},
		{"list", "--bogus"},
		{"new"},
		{"new", "--title", "x", "extra"},
		{"new", "--title", "x", "--base", "main", "--head", "main", "--no-push"},
		{"new", "--title", "x", "--base", "main", "--head", "missing", "--no-push"},
		{"comment"},
		{"show", "missing"},
		{"update", "missing"},
		{"approve"},
		{"merge"},
		{"close"},
		{"reopen"},
		{"attach"},
		{"list", "extra"},
		{"list", "--state", "bogus"},
	} {
		out, errOut, err := captureCommand(t, func() error { return cmdChange(tc) })
		_ = out
		_ = errOut
		if len(tc) > 0 && tc[0] == "help" {
			if err != nil {
				t.Errorf("change help failed: %v", err)
			}
			continue
		}
		if err == nil {
			t.Errorf("change %v unexpectedly succeeded", tc)
		}
	}

	// Create a linked issue first, then open a request that closes it.
	out, _ := mustCLI(t, func() error { return cmdIssue([]string{"new", "--title", "Linked", "--no-push"}) })
	issueID := strings.Split(strings.TrimSpace(out), "\t")[0]
	out, errOut := mustCLI(t, func() error {
		return cmdChange([]string{"new", "--title", "Add feature", "--base", "main", "--head", "feature", "--closes", "#1", "-m", "body", "--no-push"})
	})
	parts := strings.Split(strings.TrimSpace(out), "\t")
	if len(parts) < 4 || parts[1] != "main" || parts[3] != "Add feature" || !strings.Contains(errOut, "committed locally") {
		t.Fatalf("change new = %q / %q", out, errOut)
	}
	requestID := parts[0]
	if !strings.Contains(errOut, "closes "+issueID) {
		t.Fatalf("change new stderr = %q", errOut)
	}
	out, _ = mustCLI(t, func() error { return cmdChange([]string{"show", requestID}) })
	if !strings.Contains(out, "Add feature") {
		t.Fatalf("change show = %q", out)
	}
	out, _ = mustCLI(t, func() error { return cmdChange([]string{"list"}) })
	if !strings.Contains(out, "#2") || !strings.Contains(out, "Add feature") {
		t.Fatalf("change list = %q", out)
	}
	out, _ = mustCLI(t, func() error { return cmdChange([]string{"list", "--state", "all", "--format", "json"}) })
	if !strings.Contains(out, `"id":`) || !strings.Contains(out, "Add feature") {
		t.Fatalf("change list json = %q", out)
	}
	// Comment lifecycle and validation.
	out, _ = mustCLI(t, func() error {
		return cmdChange([]string{"comment", requestID, "-m", "review note", "--no-push"})
	})
	commentID := strings.TrimSpace(out)
	if commentID == "" {
		t.Fatal("change comment returned no id")
	}
	mustCLI(t, func() error {
		return cmdChange([]string{"edit-comment", requestID, commentID, "-m", "edited note", "--no-push"})
	})
	mustCLI(t, func() error {
		return cmdChange([]string{"rm-comment", requestID, commentID, "--no-push"})
	})
	wantCLIError(t, func() error {
		return cmdChange([]string{"comment", requestID, "--no-push"})
	})
	wantCLIError(t, func() error {
		return cmdChange([]string{"comment", requestID, "-m", "x", "--path", "feature.txt", "--no-push"})
	})
	wantCLIError(t, func() error {
		return cmdChange([]string{"comment", requestID, "-m", "x", "--side", "new", "--no-push"})
	})
	wantCLIError(t, func() error {
		return cmdChange([]string{"comment", requestID, "-m", "x", "--path", "feature.txt", "--line", "1", "--side", "bogus", "--no-push"})
	})
	wantCLIError(t, func() error {
		return cmdChange([]string{"comment", requestID, "-m", "x", "--path", "missing", "--line", "1", "--no-push"})
	})
	wantCLIError(t, func() error {
		return cmdChange([]string{"comment", requestID, "-m", "x", "--path", "feature.txt", "--line", "1", "--reply-to", commentID, "--no-push"})
	})
	wantCLIError(t, func() error {
		return cmdChange([]string{"edit-comment", requestID, "missing", "-m", "x", "--no-push"})
	})
	wantCLIError(t, func() error {
		return cmdChange([]string{"rm-comment", requestID, "missing", "--no-push"})
	})
	// Review submission on the new side.
	out, _ = mustCLI(t, func() error {
		return cmdChange([]string{"review", requestID, "-m", `{"summary":"line note","comments":[{"body":"line note","path":"feature.txt","line":1}]}`, "--no-push"})
	})
	if strings.TrimSpace(out) == "" {
		t.Fatal("review submission returned no id")
	}
	// Update details, target, closes; clear closes.
	mustCLI(t, func() error {
		return cmdChange([]string{"update", requestID, "--title", "Updated title", "-m", "updated body", "--base", "main", "--head", "feature", "--closes", "#1", "--no-push"})
	})
	mustCLI(t, func() error {
		return cmdChange([]string{"update", requestID, "--no-closes", "--no-push"})
	})
	wantCLIError(t, func() error {
		return cmdChange([]string{"update", requestID, "--no-push"})
	})
	wantCLIError(t, func() error {
		return cmdChange([]string{"update", requestID, "--title", " ", "--no-push"})
	})
	wantCLIError(t, func() error {
		return cmdChange([]string{"update", requestID, "--base=", "--no-push"})
	})
	mustCLI(t, func() error {
		return cmdChange([]string{"update", requestID, "--title", "Another title", "--no-push"})
	})
	wantCLIError(t, func() error {
		return cmdChange([]string{"update", requestID, "--closes", "#999", "--no-push"})
	})
	// Close and reopen; close is a no-op the second time.
	mustCLI(t, func() error { return cmdChange([]string{"close", requestID, "--no-push"}) })
	if _, _, err := captureCommand(t, func() error { return cmdChange([]string{"close", requestID, "--no-push"}) }); err != nil {
		t.Fatalf("second close = %v", err)
	}
	mustCLI(t, func() error { return cmdChange([]string{"reopen", requestID, "--no-push"}) })
	wantCLIError(t, func() error { return cmdChange([]string{"close", "missing", "--no-push"}) })
	wantCLIError(t, func() error { return cmdChange([]string{"reopen", "missing", "--no-push"}) })
	// Merge and approve need the instance; with no remote they fail.
	wantCLIError(t, func() error { return cmdChange([]string{"merge", requestID}) })
	wantCLIError(t, func() error { return cmdChange([]string{"approve", requestID, "--no-push"}) })
	wantCLIError(t, func() error { return cmdChange([]string{"approve", requestID, "--as", "bob", "--no-push"}) })
	wantCLIError(t, func() error { return cmdChange([]string{"attach", requestID, filepath.Join(t.TempDir(), "missing")}) })
	_ = repo
}
