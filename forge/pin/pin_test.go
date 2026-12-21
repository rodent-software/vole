package pin

import (
	"path/filepath"
	"testing"
	"time"

	"rodent.software/vole/forge/identity"
)

func TestPinLifecycle(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "instance.db")
	if err := identity.Init(path); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	base := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	if err := s.Pin("repo-b", "admin", base); err != nil {
		t.Fatal(err)
	}
	if err := s.Pin("repo-a", "admin", base.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	// Pinning an existing repo again must not move it.
	if err := s.Pin("repo-b", "admin", base.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	ids, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 2 || ids[0] != "repo-b" || ids[1] != "repo-a" {
		t.Fatalf("pins = %v, want [repo-b repo-a]", ids)
	}
	if ok, err := s.Unpin("repo-b"); err != nil || !ok {
		t.Fatalf("unpin = %t, %v", ok, err)
	}
	if ok, err := s.Unpin("missing"); err != nil || ok {
		t.Fatalf("unpin missing = %t, %v", ok, err)
	}
	ids, err = s.List()
	if err != nil || len(ids) != 1 || ids[0] != "repo-a" {
		t.Fatalf("pins after unpin = %v, %v", ids, err)
	}
}
