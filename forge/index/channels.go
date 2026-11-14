package index

// Release channels: channels/<name>.md on the metadata branch names one release.
// The rows are derived with the rest of the branch, so a channel page and a
// release page's badges are two reads of one snapshot rather than two Git walks.

import (
	"database/sql"
	"errors"
	"time"

	"rodent.software/vole/metadata"
)

func replaceChannels(tx execer, repoID string, channels []metadata.Channel) error {
	if _, err := tx.Exec(`DELETE FROM release_channels WHERE repo_id=?`, repoID); err != nil {
		return err
	}
	for _, ch := range channels {
		if _, err := tx.Exec(
			`INSERT OR REPLACE INTO release_channels
			 (repo_id, name, tag, tag_object, updated_by, updated_at, description)
			 VALUES (?,?,?,?,?,?,?)`,
			repoID, ch.Name, ch.Release, ch.ReleaseObject, ch.UpdatedBy, ch.UpdatedAt.Unix(), ch.Description); err != nil {
			return err
		}
	}
	return nil
}

// Channels returns every channel for a repository, sorted by name.
func (s *Store) Channels(repoID string) ([]metadata.Channel, error) {
	rows, err := s.db.Query(
		`SELECT name, tag, tag_object, updated_by, updated_at, description
		 FROM release_channels WHERE repo_id=? ORDER BY name`, repoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []metadata.Channel
	for rows.Next() {
		var ch metadata.Channel
		var at int64
		if err := rows.Scan(&ch.Name, &ch.Release, &ch.ReleaseObject, &ch.UpdatedBy, &at, &ch.Description); err != nil {
			return nil, err
		}
		ch.UpdatedAt = time.Unix(at, 0).UTC()
		out = append(out, ch)
	}
	return out, rows.Err()
}

// Channel returns one channel by name.
func (s *Store) Channel(repoID, name string) (metadata.Channel, bool, error) {
	var ch metadata.Channel
	var at int64
	err := s.db.QueryRow(
		`SELECT name, tag, tag_object, updated_by, updated_at, description
		 FROM release_channels WHERE repo_id=? AND name=?`, repoID, name).
		Scan(&ch.Name, &ch.Release, &ch.ReleaseObject, &ch.UpdatedBy, &at, &ch.Description)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return metadata.Channel{}, false, nil
		}
		return metadata.Channel{}, false, err
	}
	ch.UpdatedAt = time.Unix(at, 0).UTC()
	return ch, true, nil
}

// ChannelsForTag returns the channel names that currently point at a tag,
// sorted. The release page shows them as badges.
func (s *Store) ChannelsForTag(repoID, tag string) ([]string, error) {
	rows, err := s.db.Query(
		`SELECT name FROM release_channels WHERE repo_id=? AND tag=? ORDER BY name`,
		repoID, tag)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}
