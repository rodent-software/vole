// Package sqlstore opens Vole's SQLite files with one policy.
//
// SQLite allows a single writer per database file, and every process that
// touches instance.db — the server, the push hook, sshd's key lookup command —
// shares that one slot. A handle that disagrees with the others about locking
// does not merely run slower: a deferred transaction that reads and then writes
// fails with SQLITE_BUSY the instant another writer commits in between, and the
// busy timeout does not apply to that failure. Keeping the settings in one place
// is what makes every writer queue instead of colliding.
package sqlstore

import (
	"database/sql"
	"errors"
	"time"

	sqlite "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// writeParams are the settings every connection that may write takes.
//
//   - journal_mode=WAL lets readers work while a writer holds the lock, so a
//     page read does not wait for a commit.
//   - synchronous=NORMAL costs one fsync per checkpoint instead of one per
//     commit. A power loss can drop the newest commits but cannot corrupt the
//     file, and the instance is backed up with VACUUM INTO, so the durability
//     that matters is the copy rather than the last transaction.
//   - txlock=immediate takes the write lock when the transaction begins. A
//     deferred transaction that starts by reading cannot upgrade after another
//     writer commits; SQLite answers SQLITE_BUSY immediately and never calls
//     the busy handler, so the timeout buys nothing.
//   - busy_timeout makes a second process wait for the lock instead of failing
//     the request it is serving.
const writeParams = "?_busy_timeout=5000&_journal_mode=WAL&_synchronous=NORMAL&_txlock=immediate"

// readParams are for handles that only read. journal_mode is a persistent
// property of the file, so a reader does not set it: that keeps a reader from
// needing the write lock even once. query_only makes an accidental write on a
// read path fail where it is written instead of somewhere later.
const readParams = "?_busy_timeout=5000&_query_only=1"

// Options are the settings a caller chooses per database. Everything else is
// the policy above and is not a caller's decision.
type Options struct {
	// MaxConns bounds the pool. A larger pool does not buy write concurrency:
	// SQLite takes one writer per file, so the extra connections only contend
	// for the same lock.
	MaxConns int
	// ReadOnly opens a handle that may only read. It skips the journal-mode
	// pragma and turns on query_only.
	ReadOnly bool
	// ForeignKeys turns on foreign-key enforcement. SQLite leaves it off per
	// connection, so a schema that declares references has to ask for it.
	ForeignKeys bool
}

// Open opens one database file with the instance's write policy. A path that
// does not exist yet is created by SQLite on the first statement, which is how a
// fresh instance gets its tables.
func Open(path string, opt Options) (*sql.DB, error) {
	params := writeParams
	if opt.ReadOnly {
		params = readParams
	}
	if opt.ForeignKeys {
		params += "&_foreign_keys=1"
	}
	return open(path, params, opt.MaxConns)
}

func open(path, params string, maxConns int) (*sql.DB, error) {
	d, err := sql.Open("sqlite", path+params)
	if err != nil {
		return nil, err
	}
	if maxConns <= 0 {
		maxConns = 2
	}
	d.SetMaxOpenConns(maxConns)
	return d, nil
}

// RetryBusy runs fn again when SQLite answers that another connection holds the
// lock. The busy timeout already covers waiting, so this is for the answers that
// arrive immediately: a lock released and retaken between two statements, or a
// checkpoint that outlasted the timeout.
//
// fn must only touch the database. A function that also appends to the audit log
// or writes a file must not be retried, because the second attempt would record
// the same decision twice.
func RetryBusy(fn func() error) error {
	const attempts = 3
	delay := 20 * time.Millisecond
	var err error
	for attempt := 0; attempt < attempts; attempt++ {
		if err = fn(); err == nil || !IsBusy(err) {
			return err
		}
		if attempt < attempts-1 {
			time.Sleep(delay)
			delay *= 5
		}
	}
	return err
}

// IsBusy reports whether err is SQLite refusing because another connection holds
// the lock. Extended result codes carry the base code in the low byte, so the
// mask covers BUSY_SNAPSHOT as well as BUSY.
func IsBusy(err error) bool {
	var e *sqlite.Error
	if !errors.As(err, &e) {
		return false
	}
	switch e.Code() & 0xff {
	case sqlite3.SQLITE_BUSY, sqlite3.SQLITE_LOCKED:
		return true
	}
	return false
}
