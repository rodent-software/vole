package hook

import (
	"path/filepath"
	"testing"

	"github.com/rodent-software/vole/internal/identity"
)

func TestOpenNamesResolves(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "system.git")
	if err := identity.Init(dir); err != nil {
		t.Fatal(err)
	}
	s, err := identity.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.Create("keenan", "test")
	if err != nil {
		t.Fatal(err)
	}
	got := openNames(dir)(a.ID)
	if got != "keenan" {
		t.Fatalf("openNames = %q, want keenan (id %s)", got, a.ID)
	}
}
