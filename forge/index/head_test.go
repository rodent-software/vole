package index

// The head summary is what the landing card shows: the default branch tip and
// the language it is mostly made of. It is written when a push lands and when a
// rebuild runs, so a page read does not start git.

import (
	"testing"

	"github.com/rodent-software/vole/core/git"
)

func seedHead(t *testing.T, g *git.Repo, files map[string][]byte) string {
	t.Helper()
	commit, err := git.CommitFiles(g, "refs/heads/main", func(f map[string][]byte) error {
		for path, body := range files {
			f[path] = body
		}
		return nil
	}, "the first commit", "keenan")
	if err != nil {
		t.Fatal(err)
	}
	return commit
}

func TestRefreshHeadRecordsTheDefaultBranch(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	m.DefaultBranch = "main"
	commit := seedHead(t, g, map[string][]byte{
		"main.go":   []byte("package main\n"),
		"README.md": []byte("readme\n"),
	})
	if _, err := s.RefreshHead(m); err != nil {
		t.Fatal(err)
	}
	e, err := s.Get("demo")
	if err != nil {
		t.Fatal(err)
	}
	if e.HeadSHA != commit || e.HeadSubject != "the first commit" || e.HeadAuthor != "keenan" {
		t.Fatalf("head summary = %+v, want %s / the first commit / keenan", e, commit)
	}
	if e.HeadWhen == 0 {
		t.Fatalf("head summary has no time: %+v", e)
	}
	if e.Language != "Go" || e.LangClass != "lang-go" {
		t.Fatalf("language = %q (%q), want Go (lang-go)", e.Language, e.LangClass)
	}
}

func TestRefreshHeadClearsADeletedBranch(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	m.DefaultBranch = "main"
	seedHead(t, g, map[string][]byte{"main.go": []byte("package main\n")})
	if _, err := s.RefreshHead(m); err != nil {
		t.Fatal(err)
	}
	if err := g.DeleteRef("refs/heads/main"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RefreshHead(m); err != nil {
		t.Fatal(err)
	}
	e, err := s.Get("demo")
	if err != nil {
		t.Fatal(err)
	}
	if e.HeadSHA != "" || e.Language != "" || e.LangClass != "" {
		t.Fatalf("deleted branch left a head summary: %+v", e)
	}
}

func TestIndexRepoRestoresTheHeadSummary(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	m.DefaultBranch = "main"
	commit := seedHead(t, g, map[string][]byte{"main.go": []byte("package main\n")})
	if _, err := s.db.Exec(`UPDATE repos SET head_sha='' WHERE id=?`, m.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.IndexRepo(m); err != nil {
		t.Fatal(err)
	}
	e, err := s.Get("demo")
	if err != nil {
		t.Fatal(err)
	}
	if e.HeadSHA != commit || e.Language != "Go" {
		t.Fatalf("rebuilt head summary = %+v", e)
	}
}
