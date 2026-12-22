package repo

// The upgrade path: an instance that stored access rules in refs/vole/acl keeps them
// when the rules move into the database. That has to be measured, because the failure
// mode is silent — a repository with no rules denies everybody, admins included.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/core/git"
	"rodent.software/vole/forge/access"
)

// withACLs returns a store whose rules live in a database beside the repositories, the
// way the instance has them.
func withACLs(t *testing.T) (*Store, *access.Store) {
	t.Helper()
	root := t.TempDir()
	acls, err := access.Open(filepath.Join(root, "instance.db"))
	if err != nil {
		t.Fatal(err)
	}
	acls.AuditPath = filepath.Join(root, "audit.log")
	t.Cleanup(func() { acls.Close() })
	return New(filepath.Join(root, "repos"), "", acls), acls
}

// legacyWriteACL does what the old code did: a commit on refs/vole/acl holding
// access.json. It is how a pre-upgrade repository looks.
func legacyWriteACL(t *testing.T, m *Meta, a *access.ACL) {
	t.Helper()
	g := m.Git()
	raw, err := a.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	blob, err := g.HashObject(raw)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := g.MkTree([]git.Entry{{Mode: "100644", Type: "blob", SHA: blob, Name: ACLPath}})
	if err != nil {
		t.Fatal(err)
	}
	commit, err := g.CommitTree(tree, "", "acl: update by keenan")
	if err != nil {
		t.Fatal(err)
	}
	if err := g.UpdateRef(ACLRef, commit); err != nil {
		t.Fatal(err)
	}
}

func TestImportACLsTakesRulesFromTheOldRef(t *testing.T) {
	t.Parallel()
	st, acls := withACLs(t)
	m, err := st.Create("demo", CreateOptions{Owner: "01M5OWNER0000000000000000A"})
	if err != nil {
		t.Fatal(err)
	}
	// Drop the row the creation wrote, so the repository looks pre-upgrade, and put the
	// rules where they used to live.
	if err := acls.Delete(m.ID); err != nil {
		t.Fatal(err)
	}
	legacy := access.Empty("01M5OWNER0000000000000000A")
	if err := legacy.SetEntry("01M5WRITER000000000000000B", "write"); err != nil {
		t.Fatal(err)
	}
	legacy.Entries["01M5RUNNER000000000000000C"] = "runner"
	legacyWriteACL(t, m, legacy)

	imported, err := st.ImportACLs()
	if err != nil {
		t.Fatal(err)
	}
	if imported != 1 {
		t.Fatalf("imported %d repo(s), want 1", imported)
	}
	// The repository the caller is already holding has to see the rules too: the gate
	// reads them from the same store.
	got, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if got.RoleFor("01M5WRITER000000000000000B") != access.Maintain || !got.CanReport("01M5RUNNER000000000000000C") {
		t.Fatalf("rules did not survive the import: %+v", got)
	}

	// Idempotent: a second start takes nothing, and a database row is never overwritten
	// by a stale ref.
	again, err := st.ImportACLs()
	if err != nil || again != 0 {
		t.Fatalf("second import = %d, %v", again, err)
	}
}

func TestImportACLsLeavesRepositoriesWithoutTheRefAlone(t *testing.T) {
	t.Parallel()
	st, acls := withACLs(t)
	m, err := st.Create("demo", CreateOptions{Owner: "01M5OWNER0000000000000000A"})
	if err != nil {
		t.Fatal(err)
	}
	if err := acls.Delete(m.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := st.ImportACLs(); err != nil || n != 0 {
		t.Fatalf("imported %d repo(s) from nothing: %v", n, err)
	}
	// No rules is deny-everything, which is what a repository with no ACL ref always
	// meant — and it is why the import has to run before anybody pushes.
	got, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if got.RoleFor("01M5OWNER0000000000000000A") != access.None {
		t.Fatalf("a repository with no rules granted something: %+v", got)
	}
}

func TestDeletingARepositoryForgetsItsRules(t *testing.T) {
	t.Parallel()
	st, acls := withACLs(t)
	m, err := st.Create("demo", CreateOptions{Owner: "01M5OWNER0000000000000000A"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Delete("demo", "01M5OWNER0000000000000000A"); err != nil {
		t.Fatal(err)
	}
	if got, err := acls.Get(m.ID); err != nil || got != nil {
		t.Fatalf("rules outlived the repository: %+v, %v", got, err)
	}
}

func TestDescriptionWritesAndClears(t *testing.T) {
	t.Parallel()
	st, _ := withACLs(t)
	m, err := st.Create("demo", CreateOptions{Owner: "01M5OWNER0000000000000000A", Description: "first"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.SetDescription("  second  "); err != nil {
		t.Fatal(err)
	}
	if m.Description != "second" {
		t.Fatalf("in-memory description = %q", m.Description)
	}
	reopened, err := st.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	if reopened.Description != "second" {
		t.Fatalf("reopened description = %q", reopened.Description)
	}
	if err := m.SetDescription(""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(m.Dir, descFile)); !os.IsNotExist(err) {
		t.Fatalf("cleared description left a file: %v", err)
	}
	reopened, err = st.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	if reopened.Description != "" {
		t.Fatalf("cleared description came back as %q", reopened.Description)
	}
}

// Public is the other cheap question host policy asks: does this repository have
// an anonymous reader role? Private repository names must not reach a public
// certificate log.
func TestPublicRepositoriesAreTheOnlySitesEligibleForCertificates(t *testing.T) {
	t.Parallel()
	st, acls := withACLs(t)
	if st.Public("missing") {
		t.Fatal("a missing repository is public")
	}
	m, err := st.Create("demo", CreateOptions{Owner: "01M5OWNER0000000000000000A"})
	if err != nil {
		t.Fatal(err)
	}
	if st.Public("demo") {
		t.Fatal("a new repository with no default role is public")
	}
	acl, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	acl.Default = "read"
	if err := acls.Set(m.ID, acl, "01M5OWNER0000000000000000A", time.Now()); err != nil {
		t.Fatal(err)
	}
	if !st.Public("demo") {
		t.Fatal("a repository readable by default is not public")
	}
}

// Create writes the visibility into the initial rule set, so a public
// repository is never briefly private and there is no second write to fail.
func TestCreateWritesTheVisibilityItIsGiven(t *testing.T) {
	t.Parallel()
	st, _ := withACLs(t)

	private, err := st.Create("private", CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if st.Public("private") {
		t.Fatal("the zero visibility created a public repository")
	}
	a, err := private.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if a.Default != "none" || len(a.Entries) != 0 {
		t.Fatalf("private repository rules = %+v", a)
	}

	public, err := st.Create("public", CreateOptions{Visibility: Public})
	if err != nil {
		t.Fatal(err)
	}
	if !st.Public("public") {
		t.Fatal("a public repository is not readable by default")
	}
	a, err = public.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if a.Default != "reader" || len(a.Entries) != 0 {
		t.Fatalf("public repository rules = %+v", a)
	}

	if _, err := st.Create("unknown", CreateOptions{Visibility: "internal"}); err == nil {
		t.Fatal("an unknown visibility was accepted")
	}
}

func TestParseVisibilityAcceptsOnlyTheTwoWords(t *testing.T) {
	t.Parallel()
	for _, in := range []string{"private", " Public ", "PUBLIC"} {
		if _, err := ParseVisibility(in); err != nil {
			t.Fatalf("ParseVisibility(%q): %v", in, err)
		}
	}
	for _, in := range []string{"", "none", "internal", "public-ish"} {
		if _, err := ParseVisibility(in); err == nil {
			t.Fatalf("ParseVisibility(%q) was accepted", in)
		}
	}
}

func seedBranch(t *testing.T, m *Meta, name string) {
	t.Helper()
	g := m.Git()
	blob, err := g.HashObject([]byte("content\n"))
	if err != nil {
		t.Fatal(err)
	}
	tree, err := g.MkTree([]git.Entry{{Mode: "100644", Type: "blob", SHA: blob, Name: "README"}})
	if err != nil {
		t.Fatal(err)
	}
	commit, err := g.CommitTree(tree, "", "seed "+name)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.UpdateRef("refs/heads/"+name, commit); err != nil {
		t.Fatal(err)
	}
}

func TestDescriptionValidation(t *testing.T) {
	t.Parallel()
	st, _ := withACLs(t)
	long := strings.Repeat("a", MaxDescriptionRunes+1)
	if _, err := st.Create("long", CreateOptions{Description: long}); err == nil {
		t.Fatal("Create accepted an overlong description")
	}
	if _, err := st.Create("multiline", CreateOptions{Description: "one\ntwo"}); err == nil {
		t.Fatal("Create accepted a multiline description")
	}
	m, err := st.Create("demo", CreateOptions{Description: strings.Repeat("é", MaxDescriptionRunes)})
	if err != nil {
		t.Fatalf("Create refused a description at the character limit: %v", err)
	}
	if err := m.SetDescription(long); err == nil || !strings.Contains(err.Error(), "500 characters") {
		t.Fatalf("SetDescription(long) = %v, want a 500 character refusal", err)
	}
	if m.Description != strings.Repeat("é", MaxDescriptionRunes) {
		t.Fatalf("a rejected description changed the stored value: %q", m.Description)
	}
	if err := m.SetDescription("one\ntwo"); err == nil || !strings.Contains(err.Error(), "one line") {
		t.Fatalf("SetDescription(multiline) = %v, want a one-line refusal", err)
	}
}

func TestSetDefaultBranchRejectsReservedAndMissing(t *testing.T) {
	t.Parallel()
	st, _ := withACLs(t)
	m, err := st.Create("demo", CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	seedBranch(t, m, "trunk")
	for _, branch := range []string{"vole", "paca", "contrib/keenan/topic", "missing"} {
		if err := m.SetDefaultBranch(branch); err == nil {
			t.Fatalf("SetDefaultBranch(%q) succeeded", branch)
		}
	}
	if m.DefaultBranch != "main" || m.Git().Symref() != "main" {
		t.Fatalf("a refused branch moved HEAD: meta=%q HEAD=%q", m.DefaultBranch, m.Git().Symref())
	}
	if err := m.SetDefaultBranch("trunk"); err != nil {
		t.Fatalf("SetDefaultBranch(trunk): %v", err)
	}
	if m.DefaultBranch != "trunk" || m.Git().Symref() != "trunk" {
		t.Fatalf("default branch = %q, HEAD = %q", m.DefaultBranch, m.Git().Symref())
	}
}

func TestSetVisibilityKeepsOtherRules(t *testing.T) {
	t.Parallel()
	st, _ := withACLs(t)
	m, err := st.Create("demo", CreateOptions{Owner: "01M5OWNER0000000000000000A"})
	if err != nil {
		t.Fatal(err)
	}
	n := 2
	checks := false
	if _, err := m.UpdateACL("owner", func(a *access.ACL) error {
		a.Entries["01M5ALICE000000000000000000"] = "maintainer"
		a.Protected = []string{"refs/heads/main"}
		a.ApprovalsRequired = &n
		a.ChecksRequired = &checks
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetVisibility("owner", Public); err != nil {
		t.Fatal(err)
	}
	if !st.Public("demo") {
		t.Fatal("SetVisibility(public) did not grant anonymous read")
	}
	a, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if a.Entries["01M5ALICE000000000000000000"] != "maintainer" || len(a.Protected) != 1 || a.RequiredApprovals() != 2 || a.RequiresChecks() {
		t.Fatalf("SetVisibility rewrote other rules: %+v", a)
	}
	if _, err := m.SetVisibility("owner", Private); err != nil {
		t.Fatal(err)
	}
	if st.Public("demo") {
		t.Fatal("SetVisibility(private) left the repository public")
	}
}
