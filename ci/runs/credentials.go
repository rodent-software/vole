package runs

// A run credential is how a job acts as a bot account without holding a key that
// outlives it. The instance mints an ed25519 pair when it leases the job, stores the
// public half here with the account and the repository, and delivers the private
// half on the lease channel. The session it opens is the account's, so every rule
// that already applies to that account applies to it; what the credential adds is an
// end date.
//
// Two things end it: the run finishing, which deletes the row, and the expiry, which
// is what stops a credential whose runner was killed and never reported. Both are
// checked, because a run whose runner disappeared sends no finish and a finish that
// arrives late must not leave a usable key behind.

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// RunCredential is one run's key: who it acts as, where, and until when.
type RunCredential struct {
	Fingerprint string
	Account     string
	Repo        string
	RunID       string
	Created     time.Time
	Expires     time.Time
}

// SetRunCredential records the public half of a credential a job will be given.
// Replacing one for the same run is allowed: a retried lease mints a new key and
// the old row is dropped first.
func (s *Store) SetRunCredential(c RunCredential, now time.Time) error {
	if c.Fingerprint == "" || c.Account == "" || c.Repo == "" || c.RunID == "" {
		return errors.New("runs: a credential needs a fingerprint, an account, a repository and a run")
	}
	if !c.Expires.After(now) {
		return errors.New("runs: a credential must expire in the future")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM run_credentials WHERE run_id = ?`, c.RunID); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO run_credentials
		(fingerprint, account, repo, run_id, created, expires) VALUES (?,?,?,?,?,?)`,
		c.Fingerprint, c.Account, c.Repo, c.RunID, now.Unix(), c.Expires.Unix()); err != nil {
		return fmt.Errorf("runs: store credential: %w", err)
	}
	return tx.Commit()
}

// RunCredential resolves a fingerprint to the account it may act as. It reports nil
// when the key is unknown or has expired, so the caller has one answer for "this key
// is not a credential".
func (s *Store) RunCredential(fingerprint string, now time.Time) (*RunCredential, error) {
	var c RunCredential
	var created, expires int64
	err := s.db.QueryRow(`SELECT fingerprint, account, repo, run_id, created, expires
		FROM run_credentials WHERE fingerprint = ?`, fingerprint).
		Scan(&c.Fingerprint, &c.Account, &c.Repo, &c.RunID, &created, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("runs: read credential: %w", err)
	}
	c.Created = time.Unix(created, 0).UTC()
	c.Expires = time.Unix(expires, 0).UTC()
	if !c.Expires.After(now) {
		return nil, nil
	}
	return &c, nil
}

// DropRunCredentials removes every credential a run was issued. It is called when the
// attempt is stored, and it is not an error to drop none: a job without a bot never
// had one.
func (s *Store) DropRunCredentials(runID string) error {
	if _, err := s.db.Exec(`DELETE FROM run_credentials WHERE run_id = ?`, runID); err != nil {
		return fmt.Errorf("runs: drop credentials: %w", err)
	}
	return nil
}

// ExpiredCredentials is the maintenance sweep for rows whose runner never reported.
// It is a delete rather than a read: nothing else needs to know a key went away, and
// an expired key is already refused by RunCredential.
func (s *Store) ExpiredCredentials(now time.Time) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM run_credentials WHERE expires <= ?`, now.Unix())
	if err != nil {
		return 0, fmt.Errorf("runs: sweep credentials: %w", err)
	}
	return res.RowsAffected()
}
