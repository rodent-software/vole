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
	s.AuditPath = filepath.Join(dir, "audit.log")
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
	fields := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\t")
	if len(fields) != 5 {
		t.Fatalf("audit line has %d columns, want 5: %q", len(fields), raw)
	}
	if fields[1] != "acl.update" || fields[2] != "keenan" || fields[3] != "repo-1" {
		t.Fatalf("audit line = %q, want action acl.update by keenan on repo-1", raw)
	}
}

// An ACL change that cannot be recorded must not happen: the rule set is the
// instance's only copy, and an unrecorded grant is a grant nobody can explain.
func TestChangesFailWhenTheLogCannotBeWritten(t *testing.T) {
	t.Parallel()
	s, dir := open(t)
	blocker := filepath.Join(dir, "blocked")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.AuditPath = filepath.Join(blocker, "audit.log")
	owner := "01M5OWNER0000000000000000A"
	if err := s.Set("repo-1", Empty(owner), "keenan", time.Now().UTC()); err == nil {
		t.Fatal("Set succeeded with an unwritable audit log")
	}
	if got, err := s.Get("repo-1"); err != nil || got != nil {
		t.Fatalf("rules were written anyway: %+v, %v", got, err)
	}
	// The deletion is recorded separately because the repository's content has to
	// survive a failed audit, so it fails the same way and for the same reason.
	if err := s.RecordDelete("repo-1", "keenan"); err == nil {
		t.Fatal("RecordDelete succeeded with an unwritable audit log")
	}
}

// A key comment, a repository name and an account name are user content; none may
// add a column or a record of its own.
func TestAuditFieldsCannotInjectColumns(t *testing.T) {
	t.Parallel()
	s, dir := open(t)
	audit := filepath.Join(dir, "audit.log")
	s.AuditPath = audit
	evile := "a\tb\nc"
	if err := s.Set(evile, Empty("01M5OWNER0000000000000000A"), evile, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(audit)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(raw), "\n"); n != 1 {
		t.Fatalf("injected field wrote %d lines: %q", n, raw)
	}
	if got := len(strings.Split(strings.TrimSuffix(string(raw), "\n"), "\t")); got != 5 {
		t.Fatalf("injected field wrote %d columns: %q", got, raw)
	}
}
