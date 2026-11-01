package index

// One account's numbers, read from the feed's own rows.
//
// A profile could count issues, changes, approvals and comments from the
// per-entity tables, but then "12 issues opened" and the activity feed would be
// two statements about the same history that can disagree. The events table
// already holds exactly what the feed shows — one row per opening, comment,
// approval, state change and release — so the numbers are a grouped read of those
// rows. An account's profile and the instance feed cannot drift apart, because
// they are the same rows.
//
// Whether a row is visible is the caller's question, not this layer's: every
// function here takes the repository ids the viewer may read.

// ActorCount is one cell of a profile's numbers: how many events of one kind and
// type an account produced in one repository. State changes keep their state, so
// a closed issue and a reopened one are not mistaken for each other.
type ActorCount struct {
	RepoID string
	Kind   string // issue | change | release
	Type   string // open | comment | approval | state | release
	State  string // closed | merged | open, for state events
	N      int
}

// ActorActivity returns an account's events grouped by repository, kind, type and
// state. It is the profile's whole read: the stat panel and the per-repository
// cards are this one answer arranged two ways.
func (s *Store) ActorActivity(repoIDs []string, actor string) ([]ActorCount, error) {
	if len(repoIDs) == 0 || actor == "" {
		return nil, nil
	}
	args := make([]any, 0, len(repoIDs)+1)
	for _, id := range repoIDs {
		args = append(args, id)
	}
	args = append(args, actor)
	rows, err := s.db.Query(
		`SELECT repo_id, kind, type, state, COUNT(*) FROM events
		 WHERE repo_id IN (`+questionMarks(len(repoIDs))+`) AND actor=?
		 GROUP BY repo_id, kind, type, state`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ActorCount
	for rows.Next() {
		var c ActorCount
		if err := rows.Scan(&c.RepoID, &c.Kind, &c.Type, &c.State, &c.N); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ActorSummary is what a directory row says about one account: how many
// repositories they touched, and the three counts worth putting beside a name.
type ActorSummary struct {
	Repos   int
	Issues  int
	Changes int
	Reviews int
}

// ActorSummary answers for a whole page of names in one grouped query rather
// than one query per row. Names with nothing visible are absent from the map,
// which the directory renders as an account with no visible work, not as a zero
// somebody should be embarrassed by.
func (s *Store) ActorSummary(repoIDs, actors []string) (map[string]ActorSummary, error) {
	out := map[string]ActorSummary{}
	if len(repoIDs) == 0 || len(actors) == 0 {
		return out, nil
	}
	args := make([]any, 0, len(repoIDs)+len(actors))
	for _, id := range repoIDs {
		args = append(args, id)
	}
	for _, name := range actors {
		args = append(args, name)
	}
	rows, err := s.db.Query(
		`SELECT actor,
		        COUNT(DISTINCT repo_id),
		        COALESCE(SUM(CASE WHEN kind='issue' AND type='open' THEN 1 ELSE 0 END),0),
		        COALESCE(SUM(CASE WHEN kind='change' AND type='open' THEN 1 ELSE 0 END),0),
		        COALESCE(SUM(CASE WHEN type='approval' THEN 1 ELSE 0 END),0)
		 FROM events
		 WHERE repo_id IN (`+questionMarks(len(repoIDs))+`)
		   AND actor IN (`+questionMarks(len(actors))+`)
		 GROUP BY actor`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			name string
			sum  ActorSummary
		)
		if err := rows.Scan(&name, &sum.Repos, &sum.Issues, &sum.Changes, &sum.Reviews); err != nil {
			return nil, err
		}
		out[name] = sum
	}
	return out, rows.Err()
}
