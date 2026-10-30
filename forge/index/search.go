package index

// Universal search over everything the metadata branch holds.
//
// The search rows are derived like every other row in this package: one per
// issue, change request and comment, fed by the same refresh that maintains the
// list tables. A query runs against FTS5, so it ranks by relevance instead of
// scanning every body, and a `#42` or a ULID prefix is answered from
// entity_numbers first so the thing someone named comes first.
//
// The store does not decide who may see what. Callers pass the repository ids
// the viewer can read; a search never widens the set it was given.

import (
	"strconv"
	"strings"
	"unicode"
)

// The kinds a search row can name. Comments carry the kind of their parent, so a
// result knows which page to link to without a second lookup.
const (
	KindIssue          = "issue"
	KindRequest        = "request"
	KindIssueComment   = "issue_comment"
	KindRequestComment = "request_comment"
)

// SearchResult is one row of a search: an entity or a comment on one. ID is the
// entity id, or the comment id when Kind names a comment; ParentID is the issue
// or change a comment belongs to.
type SearchResult struct {
	RepoID   string
	Kind     string
	ID       string
	ParentID string
	Title    string
	Body     string
	Author   string
	// Number is the `#42` alias of the entity the result names (for a comment,
	// of the issue or change it is on), or 0 when numbering has not run.
	Number int
}

// commentKindFor names the comment kind that belongs to an entity kind.
func commentKindFor(kind string) string {
	if kind == KindRequest {
		return KindRequestComment
	}
	return KindIssueComment
}

// indexDocument replaces one search row. A delete first keeps a re-index from
// leaving a duplicate when the refresh replaces an entity.
func indexDocument(tx execer, repoID, kind, entityID, parentID, title, author, body string) error {
	if _, err := tx.Exec(
		`DELETE FROM search WHERE repo_id=? AND kind=? AND entity_id=?`,
		repoID, kind, entityID); err != nil {
		return err
	}
	_, err := tx.Exec(
		`INSERT INTO search(repo_id, kind, entity_id, parent_id, title, body, author)
		 VALUES(?,?,?,?,?,?,?)`,
		repoID, kind, entityID, parentID, title, body, author)
	return err
}

// deleteDocuments removes an entity's row and the comments that belong to it.
// The caller names the entity; the comment kind is derived from it.
func deleteDocuments(tx execer, repoID, kind, id string) error {
	for _, q := range []struct {
		sql  string
		kind string
	}{
		{`DELETE FROM search WHERE repo_id=? AND kind=? AND entity_id=?`, kind},
		{`DELETE FROM search WHERE repo_id=? AND kind=? AND parent_id=?`, commentKindFor(kind)},
	} {
		if _, err := tx.Exec(q.sql, repoID, q.kind, id); err != nil {
			return err
		}
	}
	return nil
}

// Search finds text in the named repositories. The order is exact references
// first (`#42`, a ULID prefix), then relevance. A term that tokenizes to nothing
// still gets the exact half.
func (s *Store) Search(repoIDs []string, term string, limit int) ([]SearchResult, error) {
	term = strings.TrimSpace(term)
	if term == "" || len(repoIDs) == 0 {
		return nil, nil
	}
	if limit <= 0 {
		limit = 30
	}
	results, err := s.searchExact(repoIDs, term)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(results))
	for _, r := range results {
		seen[resultKey(r)] = true
	}

	match := ftsQuery(term)
	if match == "" {
		return results, nil
	}
	args := make([]any, 0, len(repoIDs)+2)
	args = append(args, match)
	for _, id := range repoIDs {
		args = append(args, id)
	}
	args = append(args, limit)
	q := `SELECT repo_id, kind, entity_id, parent_id, title, author,
	             snippet(search, 5, char(1), char(2), '…', 16)
	      FROM search
	      WHERE search MATCH ? AND repo_id IN (` + placeholders(len(repoIDs)) + `)
	      ORDER BY bm25(search, 0.0, 0.0, 0.0, 0.0, 4.0, 1.0, 0.0)
	      LIMIT ?`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r SearchResult
		if err := rows.Scan(&r.RepoID, &r.Kind, &r.ID, &r.ParentID, &r.Title, &r.Author, &r.Body); err != nil {
			return nil, err
		}
		if seen[resultKey(r)] {
			continue
		}
		seen[resultKey(r)] = true
		results = append(results, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := s.fillNumbers(results); err != nil {
		return nil, err
	}
	if len(results) > limit {
		results = results[:limit]
	}
	return results, nil
}

func resultKey(r SearchResult) string {
	return r.RepoID + "\x00" + r.Kind + "\x00" + r.ID
}

const exactSelect = `SELECT n.repo_id, n.kind, n.id, n.number,
                            COALESCE(i.title, r.title, ''), COALESCE(i.author, r.author, '')
                     FROM entity_numbers n
                     LEFT JOIN issues i ON i.repo_id = n.repo_id AND i.id = n.id
                     LEFT JOIN requests r ON r.repo_id = n.repo_id AND r.id = n.id`

// searchExact answers a `#42` or a ULID prefix from the numbering table. It is
// what makes the result someone named by number the first row rather than a body
// that happens to contain the digits.
func (s *Store) searchExact(repoIDs []string, term string) ([]SearchResult, error) {
	ref := strings.TrimPrefix(term, "#")
	var (
		cond string
		arg  string
	)
	switch {
	case isNumber(ref):
		cond, arg = `n.number=?`, ref
	case isULIDPrefix(ref):
		cond, arg = `n.id LIKE ?`, strings.ToUpper(ref)+"%"
	default:
		return nil, nil
	}
	args := make([]any, 0, len(repoIDs)+1)
	for _, id := range repoIDs {
		args = append(args, id)
	}
	args = append(args, arg)
	q := exactSelect + ` WHERE n.repo_id IN (` + placeholders(len(repoIDs)) + `) AND ` + cond +
		` ORDER BY n.number, n.kind`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SearchResult
	for rows.Next() {
		var r SearchResult
		if err := rows.Scan(&r.RepoID, &r.Kind, &r.ID, &r.Number, &r.Title, &r.Author); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// fillNumbers adds the `#42` alias to the results that have one. A comment's
// number is the number of the entity it is on, which is what a reader quotes.
func (s *Store) fillNumbers(results []SearchResult) error {
	needed := map[string]map[string]bool{}
	for _, r := range results {
		id := r.ID
		if r.Kind == KindIssueComment || r.Kind == KindRequestComment {
			id = r.ParentID
		}
		if needed[r.RepoID] == nil {
			needed[r.RepoID] = map[string]bool{}
		}
		needed[r.RepoID][id] = true
	}
	numbers := map[string]int{}
	for repoID, ids := range needed {
		args := make([]any, 0, len(ids)+1)
		args = append(args, repoID)
		for id := range ids {
			args = append(args, id)
		}
		rows, err := s.db.Query(
			`SELECT id, number FROM entity_numbers WHERE repo_id=? AND id IN (`+placeholders(len(ids))+`)`,
			args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id string
			var n int
			if err := rows.Scan(&id, &n); err != nil {
				rows.Close()
				return err
			}
			numbers[repoID+"\x00"+id] = n
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
	}
	for i := range results {
		id := results[i].ID
		if results[i].Kind == KindIssueComment || results[i].Kind == KindRequestComment {
			id = results[i].ParentID
		}
		results[i].Number = numbers[results[i].RepoID+"\x00"+id]
	}
	return nil
}

// ftsQuery turns a person's search box into FTS5 syntax. The grammar stays out
// of their hands: every token is quoted, and only the last one is a prefix, so
// typing "retr" finds "retry" without letting a stray quote or hyphen change the
// meaning of the query.
func ftsQuery(term string) string {
	tokens := strings.FieldsFunc(term, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	if len(tokens) == 0 {
		return ""
	}
	for i, tok := range tokens {
		tokens[i] = `"` + strings.ReplaceAll(tok, `"`, `""`) + `"`
	}
	tokens[len(tokens)-1] += "*"
	return strings.Join(tokens, " ")
}

// placeholders renders "?,?,?" for an IN clause.
func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

func isNumber(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	n, err := strconv.Atoi(s)
	return err == nil && n > 0
}

// isULIDPrefix reports whether s looks like the start of an entity id. It is a
// heuristic: a real id prefix is still verified by the query, which returns
// nothing when no entity starts with it.
func isULIDPrefix(s string) bool {
	if len(s) < 8 || len(s) > 26 {
		return false
	}
	for _, r := range strings.ToUpper(s) {
		if !strings.ContainsRune("0123456789ABCDEFGHJKMNPQRSTVWXYZ", r) {
			return false
		}
	}
	return true
}
