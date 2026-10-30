package index

// The head summary: a repository's default branch tip and the language it is
// mostly made of.
//
// The landing page showed these from git on every request: `symbolic-ref`,
// `rev-parse`, `log -1` and `ls-tree -r` per card. They change only when a push
// moves the default branch, so the push records them and a page reads them.

import (
	"github.com/rodent-software/vole/forge/repo"
	"github.com/rodent-software/vole/internal/lang"
)

type headSummary struct {
	SHA       string
	Subject   string
	Author    string
	When      int64
	Language  string
	LangClass string
}

// RefreshHead recomputes a repository's default branch summary. It runs when a
// push lands (post-receive), on a rebuild, and after the default branch changes.
// If the recorded SHA is still the branch tip, nothing is written: a tag or
// metadata push then costs one rev-parse, not a tree walk.
func (s *Store) RefreshHead(m *repo.Meta) error {
	branch := m.DefaultBranch
	if branch == "" {
		// The hook only knows the directory and the id; the branch is the row's.
		_ = s.db.QueryRow(`SELECT default_branch FROM repos WHERE id=?`, m.ID).Scan(&branch)
	}
	if branch == "" {
		branch = m.Git().Symref()
	}
	sha := ""
	if branch != "" {
		if tip, err := m.Git().RevParse("refs/heads/" + branch); err == nil {
			sha = tip
		}
	}
	var stored string
	if err := s.db.QueryRow(`SELECT head_sha FROM repos WHERE id=?`, m.ID).Scan(&stored); err != nil {
		return err
	}
	if stored == sha {
		return nil
	}
	if sha == "" {
		// The branch was deleted (or the repository still has no commits).
		return s.setHead(m.ID, headSummary{})
	}
	h := headSummary{SHA: sha}
	if commits, err := m.Git().Log(sha, 1); err == nil && len(commits) > 0 {
		h.Subject, h.Author, h.When = commits[0].Subject, commits[0].Author, commits[0].When
	}
	if tree, err := m.Git().LsTreeR(sha); err == nil {
		h.Language, h.LangClass = lang.Top(tree)
	}
	return s.setHead(m.ID, h)
}

func (s *Store) setHead(repoID string, h headSummary) error {
	_, err := s.db.Exec(
		`UPDATE repos SET head_sha=?, head_subject=?, head_author=?, head_when=?, language=?, lang_class=? WHERE id=?`,
		h.SHA, h.Subject, h.Author, h.When, h.Language, h.LangClass, repoID)
	return err
}
