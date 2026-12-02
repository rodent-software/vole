package access

// Access rules are one row per repository in the instance database. These tests pin the
// two things the file-based version gave for free: a repository with no rules denies
// everything, and a change leaves a trace.
import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func open(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "instance.db")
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
	a.Entries["01M5RUNNER000000000000000C"] = "runner"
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
	// A blind replacement is refused: a rule set that was not read from the row
	// cannot know what it is overwriting, so it could restore a role somebody just
	// revoked.
	if err := s.Set("repo-1", Empty("01M5OWNER0000000000000000A"), "keenan", time.Now().UTC()); !errors.Is(err, ErrConflict) {
		t.Fatalf("a blind replacement = %v, want ErrConflict", err)
	}
	// A replacement through the rule set that was read is allowed, and nothing of
	// the old list survives it.
	next := Empty("01M5OWNER0000000000000000A")
	next.revision = got.revision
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

// The race the settings page used to lose: a repository admin's page was loaded
// while they were still an admin, an instance admin revokes that role, and the
// stale save then wrote the whole rule set back and restored it. A write against a
// rule set that was read before somebody else's change is now refused, so the
// revocation wins.
func TestARepoAdminSaveCannotRestoreARevokedRole(t *testing.T) {
	t.Parallel()
	s, _ := open(t)
	owner := "01M5OWNER0000000000000000A"
	if err := s.Set("repo-1", Empty(owner), "keenan", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	// Two readers load the same revision; the second is about to save a rule set
	// that says somebody is an admin.
	first, err := s.Get("repo-1")
	if err != nil {
		t.Fatal(err)
	}
	stale, err := s.Get("repo-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := first.SetEntry("eve", "admin"); err != nil {
		t.Fatal(err)
	}
	if err := s.Set("repo-1", first, "keenan", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	// The revocation lands.
	if _, err := s.Update("repo-1", "root", func(a *ACL) error {
		return a.SetEntry("eve", "none")
	}); err != nil {
		t.Fatal(err)
	}
	// The stale save cannot restore it.
	if err := s.Set("repo-1", stale, "keenan", time.Now().UTC()); !errors.Is(err, ErrConflict) {
		t.Fatalf("a stale write = %v, want ErrConflict", err)
	}
	got, err := s.Get("repo-1")
	if err != nil {
		t.Fatal(err)
	}
	if got.RoleFor("eve") == Admin {
		t.Fatalf("a stale write restored a revoked role: %+v", got.Entries)
	}
}

// Update changes the row as it is now, so a change to one field cannot undo a
// concurrent change to another.
func TestUpdateKeepsAConcurrentChange(t *testing.T) {
	t.Parallel()
	s, _ := open(t)
	if _, err := s.Update("repo-1", "keenan", func(a *ACL) error {
		return a.SetEntry("owner", "admin")
	}); err != nil {
		t.Fatal(err)
	}
	// Both writers loaded nothing in particular; each applies the field it owns.
	if _, err := s.Update("repo-1", "keenan", func(a *ACL) error {
		return a.SetEntry("alice", "maintain")
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update("repo-1", "keenan", func(a *ACL) error {
		return a.SetEntry("bob", "read")
	}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get("repo-1")
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]Role{"owner": Admin, "alice": Maintain, "bob": Read} {
		if got.RoleFor(name) != want {
			t.Fatalf("%s = %v, want %v (entries %+v)", name, got.RoleFor(name), want, got.Entries)
		}
	}
}

// Concurrent field-scoped edits all survive: the store retries the compare-and-swap
// instead of dropping the losers.
func TestConcurrentUpdatesAllLand(t *testing.T) {
	t.Parallel()
	s, _ := open(t)
	const writers = 8
	var wg sync.WaitGroup
	errs := make(chan error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			name := fmt.Sprintf("account-%d", i)
			_, err := s.Update("repo-1", "keenan", func(a *ACL) error {
				return a.SetEntry(name, "read")
			})
			if err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("Update: %v", err)
	}
	got, err := s.Get("repo-1")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < writers; i++ {
		if name := fmt.Sprintf("account-%d", i); got.RoleFor(name) != Read {
			t.Fatalf("%s did not land: %+v", name, got.Entries)
		}
	}
}

// A retired account stops counting even while its name is still in the rules: the
// row outlives the account, so membership alone is not a grant that lasts.
func TestRetiredAccountsStopCounting(t *testing.T) {
	t.Parallel()
	s, _ := open(t)
	s.Active = func(name string) bool { return name != "retired" && name != "retired-runner" }
	if _, err := s.Update("repo-1", "keenan", func(a *ACL) error {
		if err := a.SetEntry("retired", "maintain"); err != nil {
			return err
		}
		a.Entries["retired-runner"] = "runner"
		a.Entries["active-runner"] = "runner"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get("repo-1")
	if err != nil {
		t.Fatal(err)
	}
	if got.EligibleApprover("retired") {
		t.Fatal("a retired maintainer still counts as an approver")
	}
	if !got.EligibleApprover("keenan") && got.RoleFor("keenan") == Admin {
		t.Fatal("an active admin stopped counting")
	}
	if got.CanReport("retired-runner") {
		t.Fatal("a retired runner still counts as a runner")
	}
	if !got.CanReport("active-runner") {
		t.Fatal("an active runner stopped counting")
	}
}

// An approval needs current standing, not just a file on the branch: a contributor
// who writes approvals/<their-own-name>.md cannot satisfy a review.
func TestEligibleApproverNeedsMaintainOrAdmin(t *testing.T) {
	t.Parallel()
	s, _ := open(t)
	if _, err := s.Update("repo-1", "keenan", func(a *ACL) error {
		if err := a.SetEntry("writer", "contribute"); err != nil {
			return err
		}
		a.Default = "read"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get("repo-1")
	if err != nil {
		t.Fatal(err)
	}
	if got.EligibleApprover("writer") {
		t.Fatal("a contributor's approval counts")
	}
	if got.EligibleApprover("stranger") {
		t.Fatal("an approval from somebody with only the default role counts")
	}
}
