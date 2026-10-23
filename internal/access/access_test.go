package access

// Access rules are one row per repository in the instance database. These tests pin the
// two things the file-based version gave for free: a repository with no rules denies
// everything, and a change leaves a trace.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rodent-software/vole/internal/acl"
)

func open(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "users.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, dir
}

func TestRulesRoundTripAndReplace(t *testing.T) {
	t.Parallel()
	s, _ := open(t)
	if a, err := s.Get("repo-1"); err != nil || a != nil {
		t.Fatalf("a repository with no rules returned %+v, %v", a, err)
	}

	a := acl.Empty("01M5OWNER0000000000000000A")
	if err := a.SetEntry("01M5WRITER000000000000000B", "write"); err != nil {
		t.Fatal(err)
	}
	a.Protected = []string{"refs/heads/main"}
	a.SetRunners([]string{"01M5RUNNER000000000000000C"})
	if err := s.Set("repo-1", a, "keenan", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}

	got, err := s.Get("repo-1")
	if err != nil || got == nil {
		t.Fatalf("get: %+v, %v", got, err)
	}
	if got.RoleFor("01M5WRITER000000000000000B") != acl.Write ||
		!got.CanReport("01M5RUNNER000000000000000C") ||
		len(got.Protected) != 1 {
		t.Fatalf("rules came back different: %+v", got)
	}

	// A replacement is a replacement: nothing of the old list survives.
	next := acl.Empty("01M5OWNER0000000000000000A")
	if err := s.Set("repo-1", next, "keenan", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Get("repo-1")
	if got.RoleFor("01M5WRITER000000000000000B") != acl.None {
		t.Fatalf("the previous rule survived a replacement: %+v", got)
	}

	// Deleting the repository forgets its rules, so a new repository with a recycled id
	// cannot inherit them.
	if err := s.Delete("repo-1"); err != nil {
		t.Fatal(err)
	}
	if a, err := s.Get("repo-1"); err != nil || a != nil {
		t.Fatalf("rules survived deletion: %+v, %v", a, err)
	}
}

// An access change is the one administrative act that has to leave a trace: the copy
// that lived in git kept it in the commit message.
func TestChangesAreAudited(t *testing.T) {
	t.Parallel()
	s, dir := open(t)
	audit := filepath.Join(dir, "audit.log")
	s.AuditPath = audit
	if err := s.Set("repo-1", acl.Empty("01M5OWNER0000000000000000A"), "keenan", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(audit)
	if err != nil {
		t.Fatalf("no audit line: %v", err)
	}
	if !strings.Contains(string(raw), "acl repo-1 updated by keenan") {
		t.Fatalf("audit log = %q", raw)
	}
}
