package hook

import (
	"path/filepath"
	"testing"

	"github.com/rodent-software/vole/forge/identity"
)

func TestOpenNamesResolves(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "users.db")
	if err := identity.Init(path); err != nil {
		t.Fatal(err)
	}
	s, err := identity.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_, pub := writeKey(t, filepath.Join(t.TempDir(), "key"))
	a, err := s.Create("keenan", pub, "test")
	if err != nil {
		t.Fatal(err)
	}
	got := openNames(path)(a.ID)
	if got != "keenan" {
		t.Fatalf("openNames = %q, want keenan (id %s)", got, a.ID)
	}
}
