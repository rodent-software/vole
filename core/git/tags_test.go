package git

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// tagRepo builds a repository with two commits and three tags: an annotated one
// on the first, an annotated one on the second, and a lightweight one on the
// second. Those three shapes are what the release pages have to tell apart.
func tagRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
		}
	}
	run("init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "-A")
	run("commit", "-qm", "first")
	run("tag", "-a", "v0.1.0", "-m", "the first release\n\nwith a body\n")

	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "-A")
	run("commit", "-qm", "second")
	run("tag", "-a", "v0.2.0", "-m", "the second release\n")
	run("tag", "light")
	return dir
}

// open points gitx at the git directory: a Repo carries GIT_DIR, not a
// worktree, which is what makes it work the same for a clone and a bare repo.
func open(t *testing.T, worktree string) *Repo {
	t.Helper()
	return Open(filepath.Join(worktree, ".git"))
}

func TestTagsDistinguishAnnotatedFromLightweight(t *testing.T) {
	r := open(t, tagRepo(t))
	tags, err := r.Tags()
	if err != nil {
		t.Fatalf("Tags: %v", err)
	}
	byName := map[string]Tag{}
	for _, tg := range tags {
		byName[tg.Name] = tg
	}
	if len(tags) != 3 {
		t.Fatalf("got %d tags, want 3: %+v", len(tags), tags)
	}
	ann := byName["v0.2.0"]
	if !ann.Annotated || ann.Tagger == "" || ann.Subject != "the second release" {
		t.Fatalf("annotated tag parsed wrong: %+v", ann)
	}
	light := byName["light"]
	if light.Annotated {
		t.Fatalf("lightweight tag reported as annotated: %+v", light)
	}
	// A lightweight tag has no tagger of its own, and its subject is the commit's.
	if light.Tagger != "" {
		t.Fatalf("lightweight tag has a tagger: %+v", light)
	}
	// The peeled commit is what the tarball is generated from, so it must be
	// the commit rather than the tag object even for an annotated tag.
	if want := mustRev(t, r, "HEAD"); ann.Commit != want {
		t.Fatalf("annotated tag commit = %s, want %s", ann.Commit, want)
	}
	if ann.OID == ann.Commit {
		t.Fatal("annotated tag OID should be the tag object, not the commit")
	}
}

// TestTagMessageIsNotTheCommitMessage pins the trap: for a lightweight tag,
// %(contents) is the commit message, and rendering that as release notes invents
// a release description nobody wrote.
func TestTagMessageIsNotTheCommitMessage(t *testing.T) {
	r := open(t, tagRepo(t))
	ann, err := r.Tag("v0.1.0")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ann.Message, "with a body") {
		t.Fatalf("annotated message = %q", ann.Message)
	}
	light, err := r.Tag("light")
	if err != nil {
		t.Fatal(err)
	}
	if light.Message != "" {
		t.Fatalf("lightweight tag has notes %q, want none", light.Message)
	}
	if _, err := r.Tag("nope"); err == nil {
		t.Fatal("missing tag resolved")
	}
}

func TestPreviousTagFollowsAncestry(t *testing.T) {
	r := open(t, tagRepo(t))
	head := mustRev(t, r, "HEAD")
	if got := r.PreviousTag(head); got != "v0.1.0" {
		t.Fatalf("PreviousTag(head) = %q, want v0.1.0", got)
	}
	// The first release has nothing behind it.
	first := mustRev(t, r, "v0.1.0")
	if got := r.PreviousTag(first); got != "" {
		t.Fatalf("PreviousTag(first release) = %q, want none", got)
	}

	n, err := r.CountBetween(mustRev(t, r, "v0.1.0"), head)
	if err != nil || n != 1 {
		t.Fatalf("CountBetween = %d, %v; want 1", n, err)
	}
	commits, err := r.CommitsBetween(mustRev(t, r, "v0.1.0"), head, 10)
	if err != nil || len(commits) != 1 || commits[0].Subject != "second" {
		t.Fatalf("CommitsBetween = %+v, %v", commits, err)
	}
}

func mustRev(t *testing.T, r *Repo, rev string) string {
	t.Helper()
	sha, err := r.RevParseFull(rev)
	if err != nil {
		t.Fatalf("resolve %s: %v", rev, err)
	}
	return sha
}

// TestRefsListsBranchesAndTagsTogether is the ref picker's contract: one call
// answers both lists, and each entry carries a creation time so tags can still
// be shown newest first without a second `for-each-ref`.
func TestRefsListsBranchesAndTagsTogether(t *testing.T) {
	r := open(t, tagRepo(t))
	refs, err := r.Refs("refs/heads/", "refs/tags/")
	if err != nil {
		t.Fatalf("Refs: %v", err)
	}
	byName := map[string]RefEntry{}
	for _, ref := range refs {
		byName[ref.Name] = ref
	}
	if len(refs) != 4 {
		t.Fatalf("got %d refs, want main plus three tags: %+v", len(refs), refs)
	}
	if _, ok := byName["refs/heads/main"]; !ok {
		t.Fatalf("branch missing from %+v", refs)
	}
	for _, name := range []string{"refs/tags/v0.1.0", "refs/tags/v0.2.0", "refs/tags/light"} {
		entry, ok := byName[name]
		if !ok {
			t.Fatalf("%s missing from %+v", name, refs)
		}
		if entry.When <= 0 {
			t.Fatalf("%s has no creation time: %+v", name, entry)
		}
	}
	// The annotated tag on the second commit is newer than the one on the first,
	// which is what the tag picker sorts by.
	if byName["refs/tags/v0.2.0"].When < byName["refs/tags/v0.1.0"].When {
		t.Fatalf("tag times are not ordered: %+v", refs)
	}

	only, err := r.Refs("refs/heads/")
	if err != nil {
		t.Fatalf("Refs(heads): %v", err)
	}
	if len(only) != 1 || only[0].Name != "refs/heads/main" {
		t.Fatalf("Refs(heads) = %+v", only)
	}
	none, err := r.Refs()
	if err != nil || len(none) != 0 {
		t.Fatalf("Refs() = %+v, %v; want nothing", none, err)
	}
}
