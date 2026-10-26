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
	a := Empty("01M5OWNER0000000000000000A")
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
	if got.RoleFor("01M5WRITER000000000000000B") != Write ||
		!got.CanReport("01M5RUNNER000000000000000C") ||
		len(got.Protected) != 1 {
		t.Fatalf("rules came back different: %+v", got)
	}
	// A replacement is a replacement: nothing of the old list survives.
	next := Empty("01M5OWNER0000000000000000A")
	if err := s.Set("repo-1", next, "keenan", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Get("repo-1")
	if got.RoleFor("01M5WRITER000000000000000B") != None {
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

// The store is where the roster's instance-wide role meets a repository's rules.
// A public repository gets the global grant; a private one does not, unless the
// account is an instance admin.
func TestStoreAttachesInstanceRoles(t *testing.T) {
	t.Parallel()
	s, _ := open(t)
	s.InstanceRole = func(name string) Role {
		switch name {
		case "invited":
			return Contribute
		case "boss":
			return Admin
		}
		return None
	}
	pub := Empty("owner")
	pub.Default = "read"
	if err := s.Set("public-repo", pub, "test", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	private := Empty("owner")
	if err := s.Set("private-repo", private, "test", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}

	got, err := s.Get("public-repo")
	if err != nil {
		t.Fatal(err)
	}
	if got.RoleFor("invited") != Contribute {
		t.Fatalf("public instance role = %v", got.RoleFor("invited"))
	}
	if got.RepositoryRoleFor("invited") != Read {
		t.Fatalf("repository-only role = %v, want the default read", got.RepositoryRoleFor("invited"))
	}
	got, err = s.Get("private-repo")
	if err != nil {
		t.Fatal(err)
	}
	if got.RoleFor("invited") != None {
		t.Fatalf("private repo admitted instance contributor: %v", got.RoleFor("invited"))
	}
	if got.RoleFor("boss") != Admin {
		t.Fatalf("instance admin on private repo = %v", got.RoleFor("boss"))
	}
	// A repository without a row still has to see the instance rules.
	empty := s.Attach(Empty(""))
	if empty.RoleFor("boss") != Admin {
		t.Fatalf("attached empty ACL = %v", empty.RoleFor("boss"))
	}
}

// An access change is the one administrative act that has to leave a trace: the copy
// that lived in git kept it in the commit message.
func TestChangesAreAudited(t *testing.T) {
	t.Parallel()
	s, dir := open(t)
	audit := filepath.Join(dir, "audit.log")
	s.AuditPath = audit
	if err := s.Set("repo-1", Empty("01M5OWNER0000000000000000A"), "keenan", time.Now().UTC()); err != nil {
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
