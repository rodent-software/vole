package index

import (
	"regexp"
	"strings"
)

// entityPrefixRE is the Crockford base32 alphabet of a ULID, with a floor of
// four characters that matches the CLI's unique-prefix rule. A value that is not
// a ULID prefix is refused before it reaches SQL, so LIKE metacharacters cannot
// widen the match.
var entityPrefixRE = regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{4,26}$`)

// EntityPrefix resolves an unambiguous ULID prefix to the entity's full id and
// kind. It returns ok=false for malformed prefixes, unknown prefixes, and
// prefixes shared by more than one entity. Matching is case-insensitive because
// ULIDs are conventionally upper-case but a typed URL may not be.
func (s *Store) EntityPrefix(repoID, prefix string) (id, kind string, ok bool) {
	prefix = strings.ToUpper(strings.TrimSpace(prefix))
	if !entityPrefixRE.MatchString(prefix) {
		return "", "", false
	}
	rows, err := s.db.Query(
		`SELECT id, kind FROM entity_numbers WHERE repo_id=? AND id LIKE ? ORDER BY id LIMIT 2`,
		repoID, prefix+"%")
	if err != nil {
		return "", "", false
	}
	defer rows.Close()
	var ids, kinds []string
	for rows.Next() {
		var rowID, rowKind string
		if err := rows.Scan(&rowID, &rowKind); err != nil {
			return "", "", false
		}
		ids = append(ids, rowID)
		kinds = append(kinds, rowKind)
	}
	if err := rows.Err(); err != nil || len(ids) != 1 {
		return "", "", false
	}
	return ids[0], kinds[0], true
}
