package hook

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/core/git"
	"rodent.software/vole/core/images"
	"rodent.software/vole/core/lfs"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/channel"
	"rodent.software/vole/forge/identity"
	"rodent.software/vole/forge/index"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/metadata"
)

type fixture struct {
	t          *testing.T
	m          *repo.Meta
	head       string
	instanceDB string
}

func newFixture(t *testing.T, blob string) *fixture {
	t.Helper()
	root := t.TempDir()
	// Access rules live in the instance database, so a fixture that pushes has to give
	// the gate the same file the repository's rules were written to.
	acls := testACLs(t, root)
	st := repo.New(filepath.Join(root, "repos"), "/bin/true", acls)
	m, err := st.Create("demo", repo.CreateOptions{Owner: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	a, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SetEntry("writer", "maintain"); err != nil {
		t.Fatal(err)
	}
	if err := a.SetEntry("reader", "read"); err != nil {
		t.Fatal(err)
	}
	if err := a.SetEntry("contributor", "contribute"); err != nil {
		t.Fatal(err)
	}
	if err := m.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}

	g := m.Git()
	blobSHA, err := g.HashObject([]byte(blob))
	if err != nil {
		t.Fatal(err)
	}
	tree, err := g.MkTree([]git.Entry{{Mode: "100644", Type: "blob", SHA: blobSHA, Name: "readme.md"}})
	if err != nil {
		t.Fatal(err)
	}
	commit, err := g.CommitTree(tree, "", "initial")
	if err != nil {
		t.Fatal(err)
	}
	return &fixture{t: t, m: m, head: commit, instanceDB: testInstanceDB(root)}
}

// testInstanceDB is the instance database a test fixture uses: one file holding the
// roster and the access rules, which is what the server has.
func testInstanceDB(root string) string { return filepath.Join(root, "instance.db") }

// testSchema creates the tables the push gate reads. A real instance gets them
// from forge.Open; the hook only reads them now, so the fixture has to build the
// shape the server would have before the first push arrives.
func testSchema(t *testing.T, root string) {
	t.Helper()
	path := testInstanceDB(root)
	if err := identity.Init(path); err != nil {
		t.Fatal(err)
	}
	locks, err := lfs.OpenLocks(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := locks.Close(); err != nil {
		t.Fatal(err)
	}
	channels, err := channel.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := channels.Close(); err != nil {
		t.Fatal(err)
	}
}

func testACLs(t *testing.T, root string) *access.Store {
	t.Helper()
	testSchema(t, root)
	acls, err := access.Open(testInstanceDB(root))
	if err != nil {
		t.Fatal(err)
	}
	acls.AuditPath = filepath.Join(root, "audit.log")
	t.Cleanup(func() { acls.Close() })
	return acls
}

func (f *fixture) run(actor, ref string, maxBlob int64) (int, string) {
	f.t.Helper()
	return f.runWith(Config{
		Actor:        actor,
		MaxBlobBytes: maxBlob,
	}, ref)
}

// runWith runs pre-receive with a full config, so LFS rules can be exercised.
func (f *fixture) runWith(cfg Config, ref string) (int, string) {
	f.t.Helper()
	cfg.RepoDir = f.m.Dir
	if cfg.InstanceDB == "" {
		cfg.InstanceDB = f.instanceDB
	}
	var out bytes.Buffer
	cfg.In = strings.NewReader(git.ZeroSHA + " " + f.head + " " + ref + "\n")
	cfg.Out = &out
	return PreReceive(cfg), out.String()
}

// runFrom is a push that starts at an existing metadata commit, which is what a job's
// write looks like: the branch is already there and the push adds to it.
func (f *fixture) runFrom(cfg Config, old, ref string) (int, string) {
	f.t.Helper()
	cfg.RepoDir = f.m.Dir
	if cfg.InstanceDB == "" {
		cfg.InstanceDB = f.instanceDB
	}
	var out bytes.Buffer
	cfg.In = strings.NewReader(old + " " + f.head + " " + ref + "\n")
	cfg.Out = &out
	return PreReceive(cfg), out.String()
}

// runUpdate runs one ref update from any old value to any new value, which is what
// a deletion and a rewrite need.
func (f *fixture) runUpdate(cfg Config, old, next, ref string) (int, string) {
	f.t.Helper()
	cfg.RepoDir = f.m.Dir
	if cfg.InstanceDB == "" {
		cfg.InstanceDB = f.instanceDB
	}
	var out bytes.Buffer
	cfg.In = strings.NewReader(old + " " + next + " " + ref + "\n")
	cfg.Out = &out
	return PreReceive(cfg), out.String()
}

func (f *fixture) setACL(mut func(*access.ACL)) {
	f.t.Helper()
	a, err := f.m.ACL()
	if err != nil {
		f.t.Fatal(err)
	}
	mut(a)
	if err := f.m.SetACL(a, "test"); err != nil {
		f.t.Fatal(err)
	}
}

func TestOwnerCanPush(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "hello\n")
	if code, out := f.run("owner", "refs/heads/main", 0); code != 0 {
		t.Fatalf("owner push rejected: %s", out)
	}
	if code, out := f.run("writer", "refs/heads/feature/x", 0); code != 0 {
		t.Fatalf("writer push rejected: %s", out)
	}
}

func TestContributorCanPushOnlyTheirNamespace(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "hello\n")
	own := "refs/heads/contrib/contributor/topic"
	if code, out := f.run("contributor", own, 0); code != 0 {
		t.Fatalf("contributor push to their namespace was rejected: %s", out)
	}
	for _, ref := range []string{
		"refs/heads/main",
		"refs/heads/contrib/someone-else/topic",
		"refs/heads/contrib/contributor",
		"refs/tags/contrib/contributor/v1",
	} {
		code, out := f.run("contributor", ref, 0)
		if code == 0 {
			t.Fatalf("contributor was allowed to push %s", ref)
		}
		if !strings.Contains(out, "the contributor role may only push branches under refs/heads/contrib/contributor/") {
			t.Fatalf("%s: unclear rejection: %s", ref, out)
		}
	}
	// The issues branch is not a namespace rule: a contributor may write it. This push
	// would create it, which is a maintainer's act, and that is the refusal it gets.
	if code, out := f.run("contributor", "refs/heads/vole", 0); code == 0 {
		t.Fatal("a contributor created the issues branch")
	} else if !strings.Contains(out, "creating the issues branch needs a maintainer") {
		t.Fatalf("unclear rejection: %s", out)
	}
}

func TestInstanceRoleAppliesOnlyToPublicReposAndAdminEverywhere(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "hello\n")
	ident, err := identity.Open(f.instanceDB)
	if err != nil {
		t.Fatal(err)
	}
	ident.AuditPath = filepath.Join(filepath.Dir(f.instanceDB), "audit.log")
	defer ident.Close()
	if _, _, err := ident.CreateWithInviteRole("invited", access.Contribute, "test", 0); err != nil {
		t.Fatal(err)
	}

	own := "refs/heads/contrib/invited/topic"
	f.setACL(func(a *access.ACL) { a.Default = "read" })
	if code, out := f.run("invited", own, 0); code != 0 {
		t.Fatalf("instance contributor could not push their namespace to a public repo: %s", out)
	}
	if code, out := f.run("invited", "refs/heads/main", 0); code == 0 {
		t.Fatal("instance contributor pushed a shared branch")
	} else if !strings.Contains(out, "the contributor role may only push branches under") {
		t.Fatalf("unclear contributor rejection: %s", out)
	}

	f.setACL(func(a *access.ACL) { a.Default = "none" })
	if code, out := f.run("invited", own, 0); code == 0 {
		t.Fatal("instance contributor pushed to a private repo")
	} else if !strings.Contains(out, "does not have maintainer, runner, or contributor access") {
		t.Fatalf("unclear private-repo rejection: %s", out)
	}

	if _, err := ident.SetInstanceRole("invited", access.Admin, "test"); err != nil {
		t.Fatal(err)
	}
	if code, out := f.run("invited", "refs/heads/main", 0); code != 0 {
		t.Fatalf("instance admin could not push to a private repo: %s", out)
	}
}

func TestReadOnlyCannotPush(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "hello\n")
	code, out := f.run("reader", "refs/heads/main", 0)
	if code == 0 {
		t.Fatal("read-only user was allowed to push")
	}
	if !strings.Contains(out, "does not have maintainer, runner, or contributor access") {
		t.Fatalf("message should name the reason, got: %s", out)
	}
	if !strings.Contains(out, "reader") {
		t.Fatalf("message should name the actor, got: %s", out)
	}
}

// A runner publishes the one branch the instance calls the site. It may also use
// its contributor namespace and the issues branch, because the role implies
// contribute; every shared branch and tag is still a maintainer's write.
func TestRunnerPublishesTheSiteRefOnly(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "hello\n")
	f.setACL(func(a *access.ACL) { a.Entries["runner"] = "runner" })

	if code, out := f.run("runner", "refs/heads/pages", 0); code != 0 {
		t.Fatalf("runner could not publish the site: %s", out)
	}
	if code, out := f.run("runner", "refs/heads/contrib/runner/topic", 0); code != 0 {
		t.Fatalf("runner could not use its contributor namespace: %s", out)
	}
	for _, ref := range []string{"refs/heads/main", "refs/tags/v1"} {
		code, out := f.run("runner", ref, 0)
		if code == 0 {
			t.Fatalf("runner was allowed to push %s", ref)
		}
		if !strings.Contains(out, "the runner role may push its contrib branches") ||
			!strings.Contains(out, "refs/heads/pages") {
			t.Fatalf("%s: unclear rejection: %s", ref, out)
		}
	}
}

// The site branch is whatever the instance configured, not the literal "pages".
func TestRunnerPublishesTheConfiguredSiteRef(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "hello\n")
	f.setACL(func(a *access.ACL) { a.Entries["runner"] = "runner" })
	if code, out := f.runWith(Config{Actor: "runner", PagesRef: "site"}, "refs/heads/site"); code != 0 {
		t.Fatalf("runner could not publish the configured site ref: %s", out)
	}
	if code, out := f.runWith(Config{Actor: "runner", PagesRef: "site"}, "refs/heads/pages"); code == 0 {
		t.Fatalf("runner published a branch that is not the site: %s", out)
	} else if !strings.Contains(out, "refs/heads/site") {
		t.Fatalf("the refusal does not name the configured site ref: %s", out)
	}
}

// A read account that is not a runner is told which role to grant.
func TestReadOnlySitePublishNamesTheRunnerRole(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "hello\n")
	code, out := f.run("reader", "refs/heads/pages", 0)
	if code == 0 {
		t.Fatal("a read-only account published the site")
	}
	if !strings.Contains(out, "runner role") || !strings.Contains(out, "set-role") {
		t.Fatalf("the refusal does not name the fix: %s", out)
	}
}

func TestAnonymousCannotPush(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "hello\n")
	code, out := f.run("", "refs/heads/main", 0)
	if code == 0 {
		t.Fatal("anonymous push was allowed")
	}
	if !strings.Contains(out, "must be authenticated") {
		t.Fatalf("unclear message: %s", out)
	}
}

func TestProtectedBranch(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "hello\n")
	f.setACL(func(a *access.ACL) { a.Protected = []string{"refs/heads/main"} })

	if code, out := f.run("writer", "refs/heads/main", 0); code == 0 {
		t.Fatal("writer was allowed to push a protected branch")
	} else if !strings.Contains(out, "protected") {
		t.Fatalf("message should mention protection: %s", out)
	}
	if code, out := f.run("writer", "refs/heads/topic", 0); code != 0 {
		t.Fatalf("protection leaked to an unprotected ref: %s", out)
	}
	if code, out := f.run("owner", "refs/heads/main", 0); code != 0 {
		t.Fatalf("admin must be able to push a protected branch: %s", out)
	}
}

func TestOversizedBlobRejected(t *testing.T) {
	t.Parallel()
	f := newFixture(t, strings.Repeat("x", 4096))
	code, out := f.run("owner", "refs/heads/main", 1024)
	if code == 0 {
		t.Fatal("oversized blob was accepted")
	}
	if !strings.Contains(out, "over the 1024 byte limit") {
		t.Fatalf("message should state the limit: %s", out)
	}
	if code, out := f.run("owner", "refs/heads/main", 1<<20); code != 0 {
		t.Fatalf("blob under the limit was rejected: %s", out)
	}
}

func TestArbitraryRefsRejected(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "hello\n")
	// refs/vole is no longer server state (access rules moved into the database), but it
	// is still not a branch or a tag, so it is refused by the same rule as any other
	// namespace rather than by a rule of its own.
	for _, ref := range []string{"refs/notes/commits", "refs/vole/acl", "refs/vole/anything"} {
		code, out := f.run("owner", ref, 0)
		if code == 0 {
			t.Fatalf("push to %s was allowed", ref)
		}
		if !strings.Contains(out, "only refs/heads/*") {
			t.Fatalf("%s: unclear message: %s", ref, out)
		}
	}
}

// The push log is the audit trail for an ordinary push: attribution is the boundary's, so
// what the instance owes a reader is a record of what it decided. One line per accepted
// ref update, in the same log as the privileged acts.
func TestPostReceiveRecordsThePush(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	repoDir := filepath.Join(dir, "demo.git")
	if err := git.InitBare(repoDir, "main"); err != nil {
		t.Fatal(err)
	}
	audit := filepath.Join(dir, "audit.log")
	var out bytes.Buffer
	code := PostReceive(Config{
		Actor:     "keenan",
		AuditPath: audit,
		SpoolDir:  filepath.Join(dir, "spool"),
		RepoDir:   repoDir,
		In: strings.NewReader(
			"0000000000000000000000000000000000000000 aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa refs/heads/main\n" +
				"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb 0000000000000000000000000000000000000000 refs/heads/gone\n"),
		Out: &out,
	})
	if code != 0 {
		t.Fatalf("post-receive exited %d: %s", code, out.String())
	}
	line, err := os.ReadFile(audit)
	if err != nil {
		t.Fatal(err)
	}
	got := string(line)
	for _, want := range []string{
		"\tpush\tkeenan\tdemo\trefs/heads/main none -> ",
		"\tpush\tkeenan\tdemo\trefs/heads/gone ", "-> none",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("the push log is missing %q:\n%s", want, got)
		}
	}
	if n := strings.Count(got, "\tpush\t"); n != 2 {
		t.Fatalf("%d push lines for two ref updates:\n%s", n, got)
	}
	// The CI spool is still written, and a push with no spool is still recorded.
	if entries, err := runs.Next(filepath.Join(dir, "spool")); err != nil || len(entries) != 2 {
		t.Fatalf("spool = %d entries, err %v", len(entries), err)
	}
	code = PostReceive(Config{
		Actor: "keenan", AuditPath: audit, RepoDir: repoDir,
		In:  strings.NewReader("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb refs/heads/main\n"),
		Out: &out,
	})
	if code != 0 {
		t.Fatalf("a push with no spool dir exited %d", code)
	}
}

// A push log that cannot be written must not fail the push: the update already landed, and
// reporting it as rejected would make the client re-send something that worked.
func TestPostReceiveSurvivesAnUnwritableLog(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	repoDir := filepath.Join(dir, "demo.git")
	if err := git.InitBare(repoDir, "main"); err != nil {
		t.Fatal(err)
	}
	code := PostReceive(Config{
		Actor: "keenan", AuditPath: filepath.Join(dir, "no", "such", "dir", "audit.log"),
		RepoDir: repoDir,
		In:      strings.NewReader("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb refs/heads/main\n"),
		Out:     io.Discard,
	})
	if code != 0 {
		t.Fatalf("an unwritable audit log failed the push (exit %d)", code)
	}
}

// A repository can require a linked issue when a change is opened. The rule is
// checked for requests a push adds; turning it on must not block edits to the
// requests that were already there.
func TestNewChangeRequestRequiresALinkedIssueWhenConfigured(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "hello\n")
	f.setACL(func(a *access.ACL) { a.RequireLinkedIssue = true })

	g := f.m.Git()
	now := time.Now().UTC()
	iss, err := metadata.NewIssue("A bug", "details\n", "owner", nil, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.CreateIssue(g, iss, "owner"); err != nil {
		t.Fatal(err)
	}
	issueTip, err := g.RevParse(metadata.Ref)
	if err != nil {
		t.Fatal(err)
	}

	linked, err := metadata.NewRequest("Linked change", "body\n", "owner", "main", f.head, now)
	if err != nil {
		t.Fatal(err)
	}
	linked.Closes = []string{iss.ID}
	if err := metadata.CreateRequest(g, linked, "owner"); err != nil {
		t.Fatal(err)
	}
	linkedTip, err := g.RevParse(metadata.Ref)
	if err != nil {
		t.Fatal(err)
	}
	if code, out := f.runRef(Config{Actor: "owner"}, issueTip, linkedTip, metadata.Ref); code != 0 {
		t.Fatalf("a linked request was rejected: %s", out)
	}

	unlinked, err := metadata.NewRequest("Unlinked change", "body\n", "owner", "main", f.head, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.CreateRequest(g, unlinked, "owner"); err != nil {
		t.Fatal(err)
	}
	unlinkedTip, err := g.RevParse(metadata.Ref)
	if err != nil {
		t.Fatal(err)
	}
	code, out := f.runRef(Config{Actor: "owner"}, linkedTip, unlinkedTip, metadata.Ref)
	if code == 0 {
		t.Fatal("an unlinked request was accepted")
	}
	if !strings.Contains(out, "requires at least one linked issue") {
		t.Fatalf("the refusal does not explain the rule: %s", out)
	}
}

// pushFixture is a repository with a metadata branch and an index that agrees with
// it, which is what post-receive sees on a healthy instance.
func pushFixture(t *testing.T) (*repo.Meta, string) {
	t.Helper()
	root := t.TempDir()
	acls := testACLs(t, root)
	st := repo.New(filepath.Join(root, "repos"), "/bin/true", acls)
	m, err := st.Create("demo", repo.CreateOptions{Owner: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	g := m.Git()
	tree, err := g.MkTree(nil)
	if err != nil {
		t.Fatal(err)
	}
	base, err := g.CommitTree(tree, "", "initial")
	if err != nil {
		t.Fatal(err)
	}
	if err := g.UpdateRef("refs/heads/main", base); err != nil {
		t.Fatal(err)
	}
	// The metadata branch starts one commit further along, so a tree walk in the
	// trace names which of the two it read.
	first, err := g.CommitTree(tree, base, "metadata")
	if err != nil {
		t.Fatal(err)
	}
	if err := g.UpdateRef(metadata.Ref, first); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "index.db")
	store, err := index.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Upsert(m); err != nil {
		t.Fatal(err)
	}
	// A full build, so the default branch summary is current too: post-receive
	// refreshes it, and a fixture that left it empty would make that refresh read
	// trees the test is counting.
	if err := store.IndexRepo(m); err != nil {
		t.Fatal(err)
	}
	return m, path
}

// followRequest opens a request that follows branch, which is the only reason a push
// to that branch has metadata work to do.
func followRequest(t *testing.T, m *repo.Meta, branch, head string) *metadata.Request {
	t.Helper()
	req, err := metadata.NewRequest("Land it", "", "keenan", "main", head, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	req.HeadRef = branch
	if err := metadata.CreateRequest(m.Git(), req, "keenan"); err != nil {
		t.Fatal(err)
	}
	return req
}

// A push to a branch no open request follows moves no metadata, so post-receive must
// not read the branch or queue a commit behind the people writing in it. The index is
// what makes the answer cheap; without one, the hook falls back to doing the work.
func TestPostReceiveOnlySyncsBranchesARequestFollows(t *testing.T) {
	m, indexDB := pushFixture(t)
	head := "00112233445566778899aabbccddeeff00112233"
	req := followRequest(t, m, "feature", head)
	reindex(t, m, indexDB)

	// Every child git logs its argv, so "was the metadata branch read?" is a question
	// the test can answer rather than infer.
	trace := filepath.Join(t.TempDir(), "git.trace")
	t.Setenv("GIT_TRACE", trace)

	before, err := m.Git().RevParseRaw(metadata.Ref)
	if err != nil {
		t.Fatal(err)
	}
	push := func(branch, newTip string) {
		t.Helper()
		var out bytes.Buffer
		code := PostReceive(Config{
			Actor:   "keenan",
			RepoDir: m.Dir,
			RepoID:  m.ID,
			IndexDB: indexDB,
			Out:     &out,
			In:      strings.NewReader(git.ZeroSHA + " " + newTip + " refs/heads/" + branch + "\n"),
		})
		if code != 0 {
			t.Fatalf("post-receive exited %d: %s", code, out.String())
		}
	}
	reads := func() int {
		t.Helper()
		data, err := os.ReadFile(trace)
		if os.IsNotExist(err) {
			return 0
		}
		if err != nil {
			t.Fatal(err)
		}
		return bytes.Count(data, []byte("ls-tree"))
	}

	// A branch nobody proposes from: nothing follows it, so the branch is not read.
	push("other", head)
	if n := reads(); n != 0 {
		t.Fatalf("a push to an unfollowed branch read the metadata tree %d time(s)", n)
	}
	if after, err := m.Git().RevParseRaw(metadata.Ref); err != nil || after != before {
		t.Fatalf("a push to an unfollowed branch moved %s: %s -> %s (%v)", metadata.Ref, before, after, err)
	}

	// The branch a request follows is read, and the push moves that request's head.
	if err := os.Remove(trace); err != nil {
		t.Fatal(err)
	}
	next := "ffeeddccbbaa99887766554433221100ffeeddcc"
	push("feature", next)
	if n := reads(); n == 0 {
		t.Fatal("a push to a followed branch did not read the metadata tree")
	}
	if after, err := m.Git().RevParseRaw(metadata.Ref); err != nil || after == before {
		t.Fatalf("a push to a followed branch did not move %s", metadata.Ref)
	}
	synced, err := metadata.GetRequest(m.Git(), req.ID)
	if err != nil {
		t.Fatal(err)
	}
	if synced.Head != next {
		t.Fatalf("the request follows %s, want %s", synced.Head, next)
	}
}

// reindex brings the fixture's index up to the metadata branch, the way a web write
// would have: without it the hook correctly decides it cannot answer from a stale
// index and reads the branch.
func reindex(t *testing.T, m *repo.Meta, path string) {
	t.Helper()
	store, err := index.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Ensure(m); err != nil {
		t.Fatal(err)
	}
}

// With no index to ask, the hook cannot rule a follower out, so it has to read the
// branch: the sync is worth more than the read.
func TestPostReceiveSyncsWithoutAnIndex(t *testing.T) {
	t.Parallel()
	m, _ := pushFixture(t)
	head := "00112233445566778899aabbccddeeff00112233"
	req := followRequest(t, m, "feature", head)
	before, err := m.Git().RevParseRaw(metadata.Ref)
	if err != nil {
		t.Fatal(err)
	}
	next := "ffeeddccbbaa99887766554433221100ffeeddcc"
	var out bytes.Buffer
	code := PostReceive(Config{
		Actor:   "keenan",
		RepoDir: m.Dir,
		RepoID:  m.ID,
		Out:     &out,
		In:      strings.NewReader(git.ZeroSHA + " " + next + " refs/heads/feature\n"),
	})
	if code != 0 {
		t.Fatalf("post-receive exited %d: %s", code, out.String())
	}
	if after, err := m.Git().RevParseRaw(metadata.Ref); err != nil || after == before {
		t.Fatalf("%s did not move: %s -> %s (%v)", metadata.Ref, before, after, err)
	}
	got, err := metadata.GetRequest(m.Git(), req.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Head != next {
		t.Fatalf("the request follows %s, want %s", got.Head, next)
	}
}

// The artifacts branch is a store, not source history: a maintainer may write it,
// and so may the credential a build job runs with, but a runner's own key may not.
// The runner role publishes the artifacts branch with its own key, with no job
// credential and no change request: the same account already uploads the blobs
// and runs the code that builds the image.
func TestArtifactsBranchIsARunnerWrite(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "hello\n")
	f.setACL(func(a *access.ACL) { a.Entries["runner"] = "runner" })

	if code, out := f.run("runner", images.Ref, 0); code != 0 {
		t.Fatalf("the runner role could not publish the artifacts branch: %s", out)
	}
	if code, out := f.run("writer", images.Ref, 0); code != 0 {
		t.Fatalf("a maintainer could not publish the artifacts branch: %s", out)
	}
	for _, actor := range []string{"contributor", "reader"} {
		if code, out := f.run(actor, images.Ref, 0); code == 0 {
			t.Fatalf("%s published the artifacts branch: %s", actor, out)
		}
	}
	if code, out := f.run("contributor", images.Ref, 0); code == 0 {
		t.Fatalf("a contributor published the artifacts branch: %s", out)
	} else if !strings.Contains(out, "needs the runner role or maintain access") {
		t.Fatalf("unclear refusal: %s", out)
	}

	// Publishing images does not make the runner a shared-branch writer.
	if code, out := f.run("runner", "refs/heads/main", 0); code == 0 {
		t.Fatalf("the runner role pushed a source branch: %s", out)
	}

	// A rewrite of the store is still an admin act: the branch is content-addressed,
	// and a rewind can orphan a digest a workflow still names.
	g := f.m.Git()
	tip, err := git.CommitFiles(g, images.Ref, func(files map[string][]byte) error {
		files["index.json"] = []byte("{\"schemaVersion\":1}\n")
		return nil
	}, "paca: init", "runner")
	if err != nil {
		t.Fatal(err)
	}
	if code, out := f.runUpdate(Config{Actor: "runner"}, tip, f.head, images.Ref); code == 0 {
		t.Fatalf("the runner role rewrote the artifacts branch: %s", out)
	} else if !strings.Contains(out, "rewriting history requires admin access") {
		t.Fatalf("unclear refusal: %s", out)
	}
}

// Deleting the store orphans every digest a workflow may name, so it is an admin
// act and it is recorded.
func TestArtifactsBranchDeletionIsAnAdminAct(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "hello\n")
	g := f.m.Git()
	tip, err := git.CommitFiles(g, images.Ref, func(files map[string][]byte) error {
		files["index.json"] = []byte("{\"schemaVersion\":1}\n")
		return nil
	}, "paca: init", "writer")
	if err != nil {
		t.Fatal(err)
	}
	if code, out := f.runUpdate(Config{Actor: "writer"}, tip, git.ZeroSHA, images.Ref); code == 0 {
		t.Fatalf("a maintainer deleted the artifacts branch: %s", out)
	} else if !strings.Contains(out, "requires admin access") {
		t.Fatalf("unclear refusal: %s", out)
	}
	logPath := filepath.Join(t.TempDir(), "audit.log")
	if code, out := f.runUpdate(Config{Actor: "owner", AuditPath: logPath}, tip, git.ZeroSHA, images.Ref); code != 0 {
		t.Fatalf("an admin could not delete the artifacts branch: %s", out)
	}
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "push.delete") {
		t.Fatalf("the deletion was not recorded: %s", raw)
	}
}

// A change request names source branches, so neither side may be the store.
func TestArtifactsBranchCannotBeAChangeTarget(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "hello\n")
	req, err := metadata.NewRequest("Store as base", "", "owner", images.Branch, f.head, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.CreateRequest(f.m.Git(), req, "owner"); err != nil {
		t.Fatal(err)
	}
	tip, err := f.m.Git().RevParse(metadata.Ref)
	if err != nil {
		t.Fatal(err)
	}
	code, out := f.runUpdate(Config{Actor: "writer"}, git.ZeroSHA, tip, metadata.Ref)
	if code == 0 {
		t.Fatalf("a change based on the artifacts branch was accepted: %s", out)
	}
	if !strings.Contains(out, "cannot be a change's base") {
		t.Fatalf("unclear refusal: %s", out)
	}
}
