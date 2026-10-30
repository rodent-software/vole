package index

// Release artifacts on the metadata branch: releases/<tag>/<name> holds a git-lfs
// pointer, and the pointer is the record. The index stores the pointer's name,
// object id and size, which is what a release page lists and what a download
// needs before it asks the LFS store for the bytes.
//
// This is the one part of the branch whose authoritative copy is a tag, not a
// file: a tag can be deleted and recreated. The rows are replaced from the tree
// whenever the releases/ path changes, so they always describe the current
// branch.

import (
	"github.com/rodent-software/vole/metadata"
)

// replaceArtifacts replaces every artifact row for a repository. Artifacts are a
// small, whole set: a release page shows a tag's files and the cost of rewriting
// the set is one statement when releases/ changes.
func replaceArtifacts(tx execer, repoID string, byTag map[string][]metadata.Artifact) error {
	if _, err := tx.Exec(`DELETE FROM artifacts WHERE repo_id=?`, repoID); err != nil {
		return err
	}
	for tag, list := range byTag {
		for _, a := range list {
			if _, err := tx.Exec(
				`INSERT OR REPLACE INTO artifacts(repo_id, tag, name, oid, size) VALUES(?,?,?,?,?)`,
				repoID, tag, a.Name, a.OID, a.Size); err != nil {
				return err
			}
		}
	}
	return nil
}

// Artifacts returns the files attached to one tag, sorted by name. A tag with
// nothing attached is an empty list, which is also what a tag that predates the
// index's first read returns; the release page shows the same "no artifacts"
// state either way.
func (s *Store) Artifacts(repoID, tag string) ([]metadata.Artifact, error) {
	rows, err := s.db.Query(
		`SELECT name, oid, size FROM artifacts WHERE repo_id=? AND tag=? ORDER BY name`,
		repoID, tag)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []metadata.Artifact
	for rows.Next() {
		var a metadata.Artifact
		if err := rows.Scan(&a.Name, &a.OID, &a.Size); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
