package sshserver

// A run log is a claim about bytes, and the store is what makes it checkable: the
// runner uploads the log, names the object id it computed, and the server records
// that id only if the bytes are really there and are the size claimed. These tests
// pin the rule for logs the way the artifact tests pin it for outputs — the log is
// no longer assembled by the server, so this check is the whole guarantee.

import (
	"testing"

	"github.com/rodent-software/vole/internal/lfs"
)

func TestCheckRunLogTrustsTheStore(t *testing.T) {
	store := lfs.New(t.TempDir(), 1<<20)
	s := &Server{cfg: Config{LFS: store}}

	text := []byte("=== demo · build · main @ 6beaa53\nok\n")
	oid, err := store.PutBytes(text)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.checkRunLog(oid, int64(len(text))); err != nil {
		t.Fatalf("a stored log was refused: %v", err)
	}

	// The size is part of the claim: a log that says the wrong length is a log whose
	// reader would be reading a different file than the one attested to.
	if err := s.checkRunLog(oid, 1); err == nil {
		t.Fatal("a size mismatch was accepted")
	}

	// An object the store does not have is not a log, whatever it is called.
	missing := "0000000000000000000000000000000000000000000000000000000000000000"
	if err := s.checkRunLog(missing, 1); err == nil {
		t.Fatal("a log naming an object that is not in the store was accepted")
	}
	if err := s.checkRunLog("not-an-oid", 1); err == nil {
		t.Fatal("a log naming something that is not an object id was accepted")
	}

	// An instance with no store cannot archive a log, and says so rather than
	// recording a pointer to nothing.
	bare := &Server{cfg: Config{}}
	if err := bare.checkRunLog(oid, int64(len(text))); err == nil {
		t.Fatal("an instance with no object store accepted a log")
	}
}
