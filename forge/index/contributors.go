package index

// A repository's contributors, counted from the work the forge records rather
// than from the author text in commits.
//
// A commit author is whatever the pusher's git config said; an account is a name
// the forge authenticated. There is no field that joins the two, so the overview
// ranks accounts by what the metadata branch proves they did: changes that
// merged, the issues those changes fixed, the issues they reported that were
// fixed, and the reviews that named the head that merged.
//
// Every count is for one repository. Whether a viewer may see that repository is
// the caller's question; the overview has already opened it before it asks.

// ContributorSummary is one account's counted work in one repository.
type ContributorSummary struct {
	// Merged is the number of change requests the account authored that reached
	// the merged state.
	Merged int
	// Fixed is the number of distinct issues closed by those merged changes.
	Fixed int
	// Reported is the number of distinct issues the account opened that a merged
	// change closed. An account that reports and fixes the same issue is counted
	// in both: diagnosing and fixing are two contributions.
	Reported int
	// Reviews is the number of merged changes whose approval names the head and
	// base that merged. An approval invalidated by a later push is not a review
	// that gated a landing, so it is not counted.
	Reviews int
}

// Total is the plain sum of the four counts. It is used only to order the
// overview's short list; it is not a score with hidden weights.
func (c ContributorSummary) Total() int {
	return c.Merged + c.Fixed + c.Reported + c.Reviews
}

// ContributorSummaries returns one row per account with counted work in the
// repository, keyed by account name. An account with nothing counted is absent
// rather than present with four zeroes.
func (s *Store) ContributorSummaries(repoID string) (map[string]ContributorSummary, error) {
	if repoID == "" {
		return map[string]ContributorSummary{}, nil
	}
	return s.ContributorSummariesFor([]string{repoID})
}

// ContributorSummariesFor returns the same counts across a set of repositories,
// summed per account. The caller has already decided the repositories are
// visible: this layer only knows the ids it was given and never widens them.
func (s *Store) ContributorSummariesFor(repoIDs []string) (map[string]ContributorSummary, error) {
	out := map[string]ContributorSummary{}
	if len(repoIDs) == 0 {
		return out, nil
	}
	args := make([]any, 0, len(repoIDs))
	for _, id := range repoIDs {
		args = append(args, id)
	}
	in := questionMarks(len(repoIDs))
	queries := []struct {
		sql string
		add func(*ContributorSummary, int)
	}{
		{
			// Changes that landed, credited to the account that wrote them.
			sql: `SELECT author, COUNT(*) FROM requests
			      WHERE repo_id IN (` + in + `) AND state='merged'
			      GROUP BY author`,
			add: func(c *ContributorSummary, n int) { c.Merged = n },
		},
		{
			// Issues those changes closed. The issue must still be closed: a
			// reopened issue is not a fix that stands. Include the repository in
			// the distinct key because ids are only unique within one repository.
			sql: `SELECT r.author, COUNT(DISTINCT rc.repo_id || ':' || rc.issue_id)
			      FROM requests r
			      JOIN request_closes rc ON rc.repo_id=r.repo_id AND rc.request_id=r.id
			      JOIN issues i          ON i.repo_id=rc.repo_id AND i.id=rc.issue_id
			      WHERE r.repo_id IN (` + in + `) AND r.state='merged' AND i.state='closed'
			      GROUP BY r.author`,
			add: func(c *ContributorSummary, n int) { c.Fixed = n },
		},
		{
			// Issues the account opened that a merged change closed. A manual
			// close without a landing is deliberately not counted: it does not
			// prove the report led to a fix.
			sql: `SELECT i.author, COUNT(DISTINCT i.repo_id || ':' || i.id)
			      FROM issues i
			      JOIN request_closes rc ON rc.repo_id=i.repo_id AND rc.issue_id=i.id
			      JOIN requests r        ON r.repo_id=rc.repo_id AND r.id=rc.request_id
			      WHERE i.repo_id IN (` + in + `) AND i.state='closed' AND r.state='merged'
			      GROUP BY i.author`,
			add: func(c *ContributorSummary, n int) { c.Reported = n },
		},
		{
			// Approvals that still name the merged head and base, which is the
			// same rule the landing gate applies to a current approval.
			sql: `SELECT a.principal, COUNT(DISTINCT a.repo_id || ':' || a.request_id)
			      FROM request_approvals a
			      JOIN requests r ON r.repo_id=a.repo_id AND r.id=a.request_id
			      WHERE a.repo_id IN (` + in + `) AND r.state='merged'
			        AND a.head=r.head AND a.base=r.base
			      GROUP BY a.principal`,
			add: func(c *ContributorSummary, n int) { c.Reviews = n },
		},
	}
	for _, q := range queries {
		rows, err := s.db.Query(q.sql, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var (
				name string
				n    int
			)
			if err := rows.Scan(&name, &n); err != nil {
				rows.Close()
				return nil, err
			}
			sum := out[name]
			q.add(&sum, n)
			out[name] = sum
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	return out, nil
}
