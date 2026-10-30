package index

import (
	"os/exec"
	"testing"

	"github.com/rodent-software/vole/core/git"
)

func TestRefreshHeadStoresRecentCommitsAndLanguages(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	m.DefaultBranch = "main"
	first := seedHead(t, g, map[string][]byte{"main.go": []byte("package main\n")})
	second, err := git.CommitFiles(g, "refs/heads/main", func(f map[string][]byte) error {
		f["main.go"] = []byte("package main\n\nfunc main() {}\n")
		f["README.md"] = []byte("# demo\n")
		return nil
	}, "the second commit", "ada")
	if err != nil {
		t.Fatal(err)
	}
	changed, err := s.RefreshHead(m)
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("the first refresh reported no change")
	}
	commits, err := s.RecentCommits(m.ID, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 2 || commits[0].SHA != second || commits[1].SHA != first {
		t.Fatalf("recent commits = %+v, want %s then %s", commits, second, first)
	}
	if commits[0].Subject != "the second commit" || commits[0].Author != "ada" {
		t.Fatalf("tip commit = %+v", commits[0])
	}
	languages, err := s.Languages(m.ID)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]int64{}
	for _, l := range languages {
		byName[l.Name] = l.Bytes
	}
	if byName["Go"] == 0 || byName["Markdown"] == 0 {
		t.Fatalf("languages = %+v, want Go and Markdown", languages)
	}
	changed, err = s.RefreshHead(m)
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Fatal("a second refresh at the same tip reported a change")
	}
}

func TestRefreshContributorsStoresAuthors(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	m.DefaultBranch = "main"
	if _, err := git.CommitFiles(g, "refs/heads/main", func(f map[string][]byte) error {
		f["main.go"] = []byte("package main\n")
		return nil
	}, "first", "keenan"); err != nil {
		t.Fatal(err)
	}
	if _, err := git.CommitFiles(g, "refs/heads/main", func(f map[string][]byte) error {
		f["main.go"] = []byte("package main // two\n")
		return nil
	}, "second", "ada"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RefreshHead(m); err != nil {
		t.Fatal(err)
	}
	if err := s.RefreshContributors(m); err != nil {
		t.Fatal(err)
	}
	list, err := s.Contributors(m.ID, 8)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("contributors = %+v, want two authors", list)
	}
	commits := map[string]int{}
	for _, c := range list {
		commits[c.Name] = c.Commits
	}
	if commits["ada"] != 1 || commits["keenan"] != 1 {
		t.Fatalf("contributors = %+v", list)
	}
}

func TestRefreshTagsStoresTagsAndReleaseEvents(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	m.DefaultBranch = "main"
	commit := seedHead(t, g, map[string][]byte{"main.go": []byte("package main\n")})
	if err := g.WriteAnnotatedTag("v1.0.0", commit, "first release", "keenan", false); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("git", "-C", g.Dir, "tag", "light", commit)
	cmd.Env = append(cmd.Environ(), "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("lightweight tag: %v: %s", err, out)
	}
	if err := s.RefreshTags(m); err != nil {
		t.Fatal(err)
	}
	tags, err := s.Tags(m.ID, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(tags) != 2 {
		t.Fatalf("tags = %+v, want two", tags)
	}
	byName := map[string]TagRow{}
	for _, tag := range tags {
		byName[tag.Name] = tag
	}
	if !byName["v1.0.0"].Annotated || byName["v1.0.0"].Commit != commit || byName["v1.0.0"].Tagger != "keenan" {
		t.Fatalf("annotated tag = %+v", byName["v1.0.0"])
	}
	if byName["light"].Annotated || byName["light"].Commit != commit {
		t.Fatalf("lightweight tag = %+v", byName["light"])
	}
	if err := g.DeleteRef("refs/tags/v1.0.0"); err != nil {
		t.Fatal(err)
	}
	if err := s.RefreshTags(m); err != nil {
		t.Fatal(err)
	}
	tags, err = s.Tags(m.ID, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(tags) != 1 || tags[0].Name != "light" {
		t.Fatalf("after deleting a tag: %+v", tags)
	}
}
