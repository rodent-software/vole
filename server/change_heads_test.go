package server_test

// The head of a change request is the commit the forge will review, so it has to
// come from the forge's view of the branch, not from a clone that may be behind.
// These tests hold the three cases: a stale local branch uses the remote tip, a
// head already in the base is refused, and a local-only branch is created with a
// note rather than silently.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func requestRecord(t *testing.T, f *fixture, id string) string {
	t.Helper()
	raw, _, err := runGit(t, filepath.Join(f.cfg.ReposDir(), f.repo+".git"),
		"show", "refs/heads/vole:changes/"+id+"/change.md")
	if err != nil {
		t.Fatalf("read request %s: %v\n%s", id, err, raw)
	}
	return raw
}

func TestChangeNewUsesTheRemoteTipWhenTheLocalBranchIsBehind(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	shared := workRepo(t, map[string]string{"readme.md": "v1\n"})
	if _, errs, err := f.git(shared, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push main: %s", errs)
	}
	mustGit(t, shared, "checkout", "-q", "-b", "feature")
	if err := os.WriteFile(filepath.Join(shared, "readme.md"), []byte("v1\nfeature\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, shared, "commit", "-qam", "feature")
	if _, errs, err := f.git(shared, "push", f.sshURL(f.repo), "feature:refs/heads/feature"); err != nil {
		t.Fatalf("push feature: %s", errs)
	}
	oldTip, _, err := runGit(t, shared, "rev-parse", "feature")
	if err != nil {
		t.Fatal(err)
	}
	oldTip = strings.TrimSpace(oldTip)

	clone := filepath.Join(t.TempDir(), "clone")
	if _, errs, err := f.git("", "clone", "-q", f.sshURL(f.repo), clone); err != nil {
		t.Fatalf("clone: %s", errs)
	}
	if _, errs, err := runGit(t, clone, "checkout", "-q", "-b", "feature", "origin/feature"); err != nil {
		t.Fatalf("checkout feature: %s", errs)
	}

	// The branch moves on the forge after the clone was taken. The clone still
	// has the old tip, which is exactly the state that recorded a no-op request
	// in #117.
	if err := os.WriteFile(filepath.Join(shared, "readme.md"), []byte("v1\nfeature\nmore\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, shared, "commit", "-qam", "feature moves on")
	if _, errs, err := f.git(shared, "push", f.sshURL(f.repo), "feature:refs/heads/feature"); err != nil {
		t.Fatalf("push moved feature: %s", errs)
	}
	newTip, _, err := runGit(t, shared, "rev-parse", "feature")
	if err != nil {
		t.Fatal(err)
	}
	newTip = strings.TrimSpace(newTip)
	if newTip == oldTip {
		t.Fatal("the fixture did not move the branch")
	}

	out, errs, err := f.cli(clone, "change", "new", "--title", "stale local head",
		"--base", "main", "--head", "feature", "-m", "why")
	if err != nil {
		t.Fatalf("change new: %v\n%s", err, errs)
	}
	if !strings.Contains(errs, "remote tip") {
		t.Fatalf("the stale branch was not explained:\n%s", errs)
	}
	id := strings.Fields(out)[0]
	record := requestRecord(t, f, id)
	if !strings.Contains(record, "head: "+newTip) {
		t.Fatalf("request did not record the remote tip %s:\n%s", newTip, record)
	}
	if !strings.Contains(record, "head_ref: feature") {
		t.Fatalf("request does not follow the branch:\n%s", record)
	}
	if strings.Contains(record, "head: "+oldTip) {
		t.Fatalf("request recorded the stale local tip %s:\n%s", oldTip, record)
	}
}

func TestChangeNewRefusesAHeadAlreadyInTheBase(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	shared := workRepo(t, map[string]string{"readme.md": "v1\n"})
	if err := os.WriteFile(filepath.Join(shared, "readme.md"), []byte("v1\nv2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, shared, "commit", "-qam", "second")
	if _, errs, err := f.git(shared, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push main: %s", errs)
	}
	first, _, err := runGit(t, shared, "rev-parse", "main~1")
	if err != nil {
		t.Fatal(err)
	}
	first = strings.TrimSpace(first)

	clone := filepath.Join(t.TempDir(), "clone")
	if _, errs, err := f.git("", "clone", "-q", f.sshURL(f.repo), clone); err != nil {
		t.Fatalf("clone: %s", errs)
	}
	if _, errs, err := runGit(t, clone, "config", "user.name", "Keenan Nemetz"); err != nil {
		t.Fatalf("config: %s", errs)
	}
	if _, errs, err := runGit(t, clone, "config", "user.email", "keenan@example.com"); err != nil {
		t.Fatalf("config: %s", errs)
	}

	for _, head := range []string{"main", first} {
		_, errs, err := f.cli(clone, "change", "new", "--title", "nothing to review",
			"--base", "main", "--head", head, "-m", "why")
		if err == nil {
			t.Fatalf("change new --head %s accepted a head already in the base", head)
		}
		if !strings.Contains(errs, "nothing to review") {
			t.Fatalf("change new --head %s: %s", head, errs)
		}
	}

	// Nothing was written by the refusals.
	if out, _, err := f.cli(clone, "change", "list", "--state", "all"); err != nil {
		t.Fatalf("change list: %v", err)
	} else if strings.TrimSpace(out) != "" {
		t.Fatalf("a refused request was written:\n%s", out)
	}

	// A real request is still allowed, and moving it onto its base is refused too.
	mustGit(t, clone, "checkout", "-q", "-b", "topic")
	if err := os.WriteFile(filepath.Join(clone, "readme.md"), []byte("v1\nv2\ntopic\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, clone, "commit", "-qam", "topic")
	if _, errs, err := f.git(clone, "push", f.sshURL(f.repo), "topic:refs/heads/topic"); err != nil {
		t.Fatalf("push topic: %s", errs)
	}
	out, errs, err := f.cli(clone, "change", "new", "--title", "real change",
		"--base", "main", "--head", "topic", "-m", "why")
	if err != nil {
		t.Fatalf("change new: %v\n%s", err, errs)
	}
	id := strings.Fields(out)[0]
	if _, errs, err := f.cli(clone, "change", "update", id, "--head", "main"); err == nil {
		t.Fatal("change update moved a request's head onto its base")
	} else if !strings.Contains(errs, "nothing to review") {
		t.Fatalf("change update --head main: %s", errs)
	}
}

func TestChangeNewNotesALocalOnlyBranch(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	shared := workRepo(t, map[string]string{"readme.md": "v1\n"})
	if _, errs, err := f.git(shared, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push main: %s", errs)
	}
	clone := filepath.Join(t.TempDir(), "clone")
	if _, errs, err := f.git("", "clone", "-q", f.sshURL(f.repo), clone); err != nil {
		t.Fatalf("clone: %s", errs)
	}
	for _, kv := range [][2]string{{"user.name", "Keenan Nemetz"}, {"user.email", "keenan@example.com"}} {
		if _, errs, err := runGit(t, clone, "config", kv[0], kv[1]); err != nil {
			t.Fatalf("config: %s", errs)
		}
	}
	mustGit(t, clone, "checkout", "-q", "-b", "local-work")
	if err := os.WriteFile(filepath.Join(clone, "readme.md"), []byte("v1\nlocal\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, clone, "commit", "-qam", "local only")
	tip, _, err := runGit(t, clone, "rev-parse", "local-work")
	if err != nil {
		t.Fatal(err)
	}
	tip = strings.TrimSpace(tip)

	out, errs, err := f.cli(clone, "change", "new", "--title", "local only",
		"--base", "main", "--head", "local-work", "-m", "why")
	if err != nil {
		t.Fatalf("change new: %v\n%s", err, errs)
	}
	if !strings.Contains(errs, "not on") {
		t.Fatalf("the local-only branch was not explained:\n%s", errs)
	}
	id := strings.Fields(out)[0]
	record := requestRecord(t, f, id)
	for _, want := range []string{"head: " + tip, "head_ref: local-work"} {
		if !strings.Contains(record, want) {
			t.Fatalf("request is missing %q:\n%s", want, record)
		}
	}
}
