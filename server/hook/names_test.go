package hook

import (
	"path/filepath"
	"testing"

	"github.com/rodent-software/vole/forge/identity"
)

func TestOpenLabelsResolves(t *testing.T) {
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
	a, err := s.Create("keenan", "Keenan O'Brien", pub, "test")
	if err != nil {
		t.Fatal(err)
	}
	got := openLabels(path)(a.ID)
	if got != "Keenan O'Brien" {
		t.Fatalf("openLabels = %q, want the display name (id %s)", got, a.ID)
	}
}
