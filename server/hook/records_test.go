package hook

// Who may report a run result, from the gate's side: the record is the runner's, so
// the questions are whether the account may report at all, whether the commit is
// signed by that account's key, and whether the record describes the job it was handed.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rodent-software/vole/ci/runs"
	"github.com/rodent-software/vole/core/git"
	"github.com/rodent-software/vole/core/id"
	"github.com/rodent-software/vole/forge/access"
	"github.com/rodent-software/vole/forge/identity"
	"github.com/rodent-software/vole/forge/repo"
	"github.com/rodent-software/vole/metadata"
)

// recordFixture is everything a record push needs: a repository, a roster, an ACL naming
// one allowed runner, and a queue with a leased job to report on.
type recordFixture struct {
	t        *testing.T
	dir      string
	repo     *repo.Meta
	usersDB  string
	runsDB   string
	runnerID string
	otherID  string
	run      *runs.Run
	current  string // the metadata branch's tip, as the fixture has pushed it
}

func newRecordFixture(t *testing.T) *recordFixture {
	t.Helper()
	dir := t.TempDir()
	usersDB := filepath.Join(dir, "users.db")
	if err := identity.Init(usersDB); err != nil {
		t.Fatal(err)
	}
	ident, err := identity.Open(usersDB)
	if err != nil {
		t.Fatal(err)
	}
	ident.AuditPath = filepath.Join(dir, "audit.log")
	defer ident.Close()

	f := &recordFixture{t: t, dir: dir, usersDB: usersDB,
		runsDB: filepath.Join(dir, "runs.db")}
	for _, u := range []struct {
		name string
		into *string
	}{
		{"runner", &f.runnerID},
		{"other", &f.otherID},
	} {
		_, pub := writeKey(t, filepath.Join(dir, u.name))
		acct, err := ident.Create(u.name, pub, "test")
		if err != nil {
			t.Fatal(err)
		}
		*u.into = acct.Name
	}

	acls, err := access.Open(usersDB)
	if err != nil {
		t.Fatal(err)
	}
	acls.AuditPath = filepath.Join(dir, "audit.log")
	t.Cleanup(func() { acls.Close() })
	st := repo.New(filepath.Join(dir, "repos"), "/bin/true", acls)
	m, err := st.Create("demo", f.runnerID, "")
	if err != nil {
		t.Fatal(err)
	}
	a, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SetEntry(f.otherID, "maintain"); err != nil {
		t.Fatal(err)
	}
	a.SetRunners([]string{f.runnerID})
	if err := m.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}
	f.repo = m

	queue, err := runs.Open(f.runsDB)
	if err != nil {
		t.Fatal(err)
	}
	defer queue.Close()
	runID, err := id.New(time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	run := runs.Run{
		ID: runID, Repo: "demo", Ref: "refs/heads/main", Branch: "main",
		SHA: strings.Repeat("ab", 20), Workflow: ".vole/workflows/ci.yaml",
		WorkflowSHA: strings.Repeat("cd", 20), Job: "build",
		Steps: []runs.Step{{Name: "test", Run: "true"}}, Created: time.Now().UTC(),
	}
	if _, err := queue.Enqueue(run, nil); err != nil {
		t.Fatal(err)
	}
	// The runner holds it, which is the only state in which a result may be reported.
	leased, err := queue.Lease(runs.LeaseRequest{Owner: f.runnerID,
		Repos: []string{"demo"}, TTL: time.Minute}, time.Now().UTC())
	if err != nil || leased == nil {
		t.Fatalf("leasing: %v %v", leased, err)
	}
	f.run = leased
	return f
}

// writeKey makes an OpenSSH key pair and returns the private path and the public line.
func writeKey(t *testing.T, base string) (string, string) {
	t.Helper()
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "test",
		"-f", base).CombinedOutput(); err != nil {
		t.Fatalf("ssh-keygen: %v: %s", err, out)
	}
	pub, err := os.ReadFile(base + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	return base, strings.TrimSpace(string(pub))
}

// record is a well-formed record for the fixture's leased job, with the attempt and
// signer the caller asks for.
func (f *recordFixture) record(attempt int, signer string) runs.Record {
	f.t.Helper()
	return runs.Record{
		RunID: f.run.ID, Attempt: attempt, Repo: "demo", Ref: f.run.Ref, SHA: f.run.SHA,
		Workflow: f.run.Workflow, WorkflowSHA: f.run.WorkflowSHA, Job: f.run.Job,
		StepsSHA: f.run.StepsSHA, Exit: 0, Finished: time.Now().UTC(),
		Signer: signer,
	}
}

// push writes a record on top of the branch and returns the new tip.
func (f *recordFixture) push(rec runs.Record) string {
	f.t.Helper()
	g := f.repo.Git()
	commit, err := runs.WriteRecord(g, metadata.Ref, rec, "runner", nil)
	if err != nil {
		f.t.Fatalf("writing the record: %v", err)
	}
	if err := g.UpdateRef(metadata.Ref, commit); err != nil {
		f.t.Fatal(err)
	}
	old := f.current
	f.current = commit
	return old
}

// preReceive runs the gate for a push of the metadata branch by one account.
func (f *recordFixture) preReceive(actor, old, new string) (int, string) {
	f.t.Helper()
	if old == "" {
		old = git.ZeroSHA
	}
	var out strings.Builder
	code := PreReceive(Config{
		RepoDir: f.repo.Dir,
		Actor:   actor,
		UsersDB: f.usersDB,
		RunsDB:  f.runsDB,
		In:      strings.NewReader(old + " " + new + " " + metadata.Ref + "\n"),
		Out:     &out,
	})
	return code, out.String()
}

func TestOnlyAnAllowedRunnerMayReportAResult(t *testing.T) {
	t.Parallel()
	f := newRecordFixture(t)

	// The allowed runner reports its attempt: accepted, because it names the account
	// that pushed it and describes the job it was leased.
	old := f.push(f.record(1, f.runnerID))
	if code, out := f.preReceive(f.runnerID, old, f.current); code != 0 {
		t.Fatalf("an allowed runner's record was refused:\n%s", out)
	}

	// A writer who is not on the runners list cannot report at all, even with a record
	// of its own making: whose build the host believes is the allowlist's question.
	other := f.record(2, f.otherID)
	old = f.push(other)
	code, out := f.preReceive(f.otherID, old, f.current)
	if code == 0 {
		t.Fatalf("a non-runner's record was accepted:\n%s", out)
	}
	if !strings.Contains(out, "not a runner") || !strings.Contains(out, "acl runners") {
		t.Fatalf("the refusal should say who may report and how to allow them:\n%s", out)
	}
}

// The record has to name the account that pushed it. That is the whole attribution rule
// now — the same one an issue's author and an approval's owner follow — so a record
// re-attributing itself to somebody else is refused at the boundary, and there is no
// second mechanism to disagree with it later.
func TestARecordCannotBeAttributedToAnotherAccount(t *testing.T) {
	t.Parallel()
	f := newRecordFixture(t)

	rec := f.record(1, f.otherID)
	old := f.push(rec)
	code, out := f.preReceive(f.runnerID, old, f.current)
	if code == 0 {
		t.Fatalf("a record naming another account was accepted:\n%s", out)
	}
	if !strings.Contains(out, "pushed it") {
		t.Fatalf("the refusal should say who pushed it:\n%s", out)
	}
}

// An unsigned record is now simply a record: attribution is the boundary's, and there is
// no signature anywhere else in the system for it to be inconsistent with.
func TestARecordNeedsNoSignature(t *testing.T) {
	t.Parallel()
	f := newRecordFixture(t)
	g := f.repo.Git()
	files, err := f.record(1, f.runnerID).Files()
	if err != nil {
		t.Fatal(err)
	}
	tree, err := git.WriteFlatTree(g, files)
	if err != nil {
		t.Fatal(err)
	}
	commit, err := g.CommitTreeAs(tree, "", "runs: run "+f.run.ID+" attempt 1: success", "runner")
	if err != nil {
		t.Fatal(err)
	}
	if err := g.UpdateRef(metadata.Ref, commit); err != nil {
		t.Fatal(err)
	}
	if code, out := f.preReceive(f.runnerID, "", commit); code != 0 {
		t.Fatalf("an unsigned record was refused:\n%s", out)
	}
}

func TestARecordIsAppendOnlyAtTheGate(t *testing.T) {
	t.Parallel()
	f := newRecordFixture(t)
	g := f.repo.Git()
	f.push(f.record(1, f.runnerID))
	oldTip := f.current

	// Editing the record of an attempt is a rewrite of evidence.
	files, err := g.FlatTree(f.current)
	if err != nil {
		t.Fatal(err)
	}
	path := runs.RecordPath(f.run.ID, 1) + "/record.md"
	// The edit has to change the blob: a record that says the same thing in the same
	// bytes would be an empty commit, which git would refuse to make anyway.
	files[path] = []byte(strings.Replace(string(files[path]), "exit: 0", "exit: 0\nnote: edited", 1))
	tree, err := git.WriteFlatTree(g, files)
	if err != nil {
		t.Fatal(err)
	}
	edited, err := g.CommitTreeAs(tree, f.current, "runs: an edit", "runner")
	if err != nil {
		t.Fatal(err)
	}
	code, out := f.preReceive(f.runnerID, oldTip, edited)
	if code == 0 {
		t.Fatalf("an edited record was accepted:\n%s", out)
	}
	if !strings.Contains(out, "never rewritten or deleted") {
		t.Fatalf("the refusal should say records are append-only:\n%s", out)
	}
}

// The record has to describe the job the queue handed *that* account. Without this an
// allowed runner could invent attempt 99 for a run that already finished and have the
// next rebuild believe it.
func TestARecordMustDescribeTheLeasedJob(t *testing.T) {
	t.Parallel()
	f := newRecordFixture(t)
	g := f.repo.Git()
	rec := f.record(99, f.runnerID)
	commit, err := runs.WriteRecord(g, metadata.Ref, rec, "runner", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.UpdateRef(metadata.Ref, commit); err != nil {
		t.Fatal(err)
	}
	code, out := f.preReceive(f.runnerID, "", commit)
	if code == 0 {
		t.Fatalf("a record for another attempt was accepted:\n%s", out)
	}
	if !strings.Contains(out, "attempt") {
		t.Fatalf("the refusal should name the attempt:\n%s", out)
	}
}

// Retirement has to reach the runners list. The list is edited by hand and the
// name stays in the ACL row after the account is retired, so membership alone
// would let a revoked account keep reporting results — and keep leasing jobs,
// which means executing repository code.
func TestARetiredRunnerMayNotReportAResult(t *testing.T) {
	t.Parallel()
	f := newRecordFixture(t)

	old := f.push(f.record(1, f.runnerID))
	ident, err := identity.Open(f.usersDB)
	if err != nil {
		t.Fatal(err)
	}
	defer ident.Close()
	ident.AuditPath = filepath.Join(f.dir, "audit.log")
	if _, err := ident.Retire(f.runnerID, "test"); err != nil {
		t.Fatalf("retire: %v", err)
	}

	code, out := f.preReceive(f.runnerID, old, f.current)
	if code == 0 {
		t.Fatalf("a retired runner's record was accepted:\n%s", out)
	}
	if !strings.Contains(out, "not a runner") {
		t.Fatalf("the refusal does not name the rule:\n%s", out)
	}
}
