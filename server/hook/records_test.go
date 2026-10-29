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

// recordFixture is everything a legacy record push needs: a repository, a roster, an ACL naming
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

func TestRunRecordPushIsRefused(t *testing.T) {
	f := newRecordFixture(t)
	rec := f.record(f.run.Attempts, f.runnerID)
	f.push(rec)

	code, out := f.preReceive(f.runnerID, "", f.current)
	if code == 0 {
		t.Fatal("a run-record push was accepted; records belong in the database now")
	}
	if !strings.Contains(out, "stored in the instance database") {
		t.Fatalf("the refusal does not name the new home:\n%s", out)
	}
}
