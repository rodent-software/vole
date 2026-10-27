package index

// The `#42` alias, as the index sees it.
//
// The number is derived from history (metadata.LoadNumbers) and cached here so a
// page render does not walk git. It is not authoritative: `vole admin index
// rebuild` recomputes every row from the metadata branch, and the answer is the
// same because the history is.

// Numbers returns every entity number in a repo, keyed by entity id.
func (s *Store) Numbers(repoID string) (map[string]int, error) {
	rows, err := s.db.Query(`SELECT id, number FROM entity_numbers WHERE repo_id=?`, repoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var id string
		var number int
		if err := rows.Scan(&id, &number); err != nil {
			return nil, err
		}
		out[id] = number
	}
	return out, rows.Err()
}

// Number returns the alias for one entity and which kind it is. An entity the
// branch does not number (a stale index, or one that does not exist) reports
// ok=false rather than zero.
func (s *Store) Number(repoID, id string) (number int, kind string, ok bool) {
	err := s.db.QueryRow(`SELECT number, kind FROM entity_numbers WHERE repo_id=? AND id=?`, repoID, id).
		Scan(&number, &kind)
	return number, kind, err == nil
}

// ByNumber resolves `#42` to the entity it names and its kind. Issues and change
// requests share one sequence, so the kind is part of the answer: the caller
// decides whether an issue or a request was asked for.
func (s *Store) ByNumber(repoID string, number int) (id, kind string, ok bool) {
	err := s.db.QueryRow(`SELECT id, kind FROM entity_numbers WHERE repo_id=? AND number=?`, repoID, number).
		Scan(&id, &kind)
	return id, kind, err == nil
}
