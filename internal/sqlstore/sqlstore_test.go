package sqlstore

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestOpenAppliesTheWritePolicy(t *testing.T) {
	t.Parallel()
	d, err := Open(filepath.Join(t.TempDir(), "instance.db"), Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	for _, c := range []struct {
		pragma string
		want   any
	}{
		{"journal_mode", "wal"},
		{"synchronous", int64(1)}, // NORMAL
		{"busy_timeout", int64(5000)},
	} {
		var got any
		if err := d.QueryRow(`PRAGMA ` + c.pragma).Scan(&got); err != nil {
			t.Fatalf("PRAGMA %s: %v", c.pragma, err)
		}
		if got != c.want {
			t.Errorf("%s = %v, want %v", c.pragma, got, c.want)
		}
	}
}

// A read-only handle is what the push hook uses: it must refuse a write rather
// than let a migration run inside somebody's push.
func TestReadOnlyRefusesAWrite(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "instance.db")

	writer, err := Open(path, Options{MaxConns: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Exec(`CREATE TABLE t (x INTEGER)`); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Exec(`INSERT INTO t VALUES (1)`); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	reader, err := Open(path, Options{MaxConns: 1, ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()

	var n int
	if err := reader.QueryRow(`SELECT count(*) FROM t`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("read = %d (%v), want 1", n, err)
	}
	if _, err := reader.Exec(`INSERT INTO t VALUES (2)`); err == nil {
		t.Fatal("a read-only handle accepted a write")
	}
}

// IsBusy is what makes the retry helper retry, so it has to recognise the error
// SQLite actually returns when a second writer's turn never comes.
func TestIsBusyRecognisesALockConflict(t *testing.T) {
	t.Parallel()
	if IsBusy(nil) || IsBusy(sql.ErrNoRows) {
		t.Fatal("an error that is not a lock conflict was reported as one")
	}

	path := filepath.Join(t.TempDir(), "instance.db")
	writer, err := Open(path, Options{MaxConns: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if _, err := writer.Exec(`CREATE TABLE t (x INTEGER)`); err != nil {
		t.Fatal(err)
	}
	// Hold the write lock for as long as the second writer is willing to wait.
	tx, err := writer.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO t VALUES (1)`); err != nil {
		t.Fatal(err)
	}
	second, err := sql.Open("sqlite", path+"?_busy_timeout=10&_txlock=immediate")
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	_, err = second.Exec(`INSERT INTO t VALUES (2)`)
	if err == nil {
		t.Fatal("two writers committed at once; the lock was not held")
	}
	if !IsBusy(err) {
		t.Fatalf("%v was not recognised as a lock conflict", err)
	}
}
