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

	"github.com/rodent-software/vole/internal/access"
	"github.com/rodent-software/vole/internal/gitx"
	"github.com/rodent-software/vole/internal/id"
	"github.com/rodent-software/vole/internal/identity"
	"github.com/rodent-software/vole/internal/issues"
	"github.com/rodent-software/vole/internal/repo"
	"github.com/rodent-software/vole/internal/runs"
	"golang.org/x/crypto/ssh"
)

// recordFixture is everything a record push needs: a repository, a roster with real
// keys, an ACL naming one allowed runner, and a queue with a leased job to report on.
type recordFixture struct {
	t        *testing.T
	dir      string
	repo     *repo.Meta
	usersDB  string
	runsDB   string
	runnerID string
	otherID  string
	runKey   string // private key path; the .pub sits beside it
	otherKey string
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
	defer ident.Close()

	f := &recordFixture{t: t, dir: dir, usersDB: usersDB,
		runsDB: filepath.Join(dir, "runs.db")}
	for _, u := range []struct {
		name string
		into *string
		key  *string
	}{
		{"runner", &f.runnerID, &f.runKey},
		{"other", &f.otherID, &f.otherKey},
	} {
		acct, err := ident.Create(u.name, "test")
		if err != nil {
			t.Fatal(err)
		}
		keyPath, pub := writeKey(t, filepath.Join(dir, u.name))
		if _, err := ident.AddKey(acct.ID, pub, "test"); err != nil {
			t.Fatal(err)
		}
		*u.into, *u.key = acct.ID, keyPath
	}

	acls, err := access.Open(usersDB)
	if err != nil {
		t.Fatal(err)
	}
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
	if err := a.SetEntry(f.otherID, "write"); err != nil {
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
func (f *recordFixture) record(attempt int, signer, keyPath string) runs.Record {
	f.t.Helper()
	line, err := os.ReadFile(keyPath + ".pub")
	if err != nil {
		f.t.Fatal(err)
	}
	pub, _, _, _, err := ssh.ParseAuthorizedKey(line)
	if err != nil {
		f.t.Fatal(err)
	}
	return runs.Record{
		RunID: f.run.ID, Attempt: attempt, Repo: "demo", Ref: f.run.Ref, SHA: f.run.SHA,
		Workflow: f.run.Workflow, WorkflowSHA: f.run.WorkflowSHA, Job: f.run.Job,
		StepsSHA: f.run.StepsSHA, Exit: 0, Finished: time.Now().UTC(),
		Signer: signer, Key: ssh.FingerprintSHA256(pub),
	}
}

// push writes a record on top of the branch and returns the new tip.
func (f *recordFixture) push(rec runs.Record, signingKey string) string {
	f.t.Helper()
	g := f.repo.Git()
	commit, err := runs.WriteRecord(g, issues.Ref, rec, "runner", signingKey, nil)
	if err != nil {
		f.t.Fatalf("writing the record: %v", err)
	}
	if err := g.UpdateRef(issues.Ref, commit); err != nil {
		f.t.Fatal(err)
	}
	old := f.current
	f.current = commit
	return old
}

// preReceive runs the gate for a push of the metadata branch by one account.
func (f *recordFixture) preReceive(actor, actorID, old, new string) (int, string) {
	f.t.Helper()
	if old == "" {
		old = gitx.ZeroSHA
	}
	var out strings.Builder
	code := PreReceive(Config{
		RepoDir: f.repo.Dir,
		Actor:   actor,
		ActorID: actorID,
		UsersDB: f.usersDB,
		RunsDB:  f.runsDB,
		In:      strings.NewReader(old + " " + new + " " + issues.Ref + "\n"),
		Out:     &out,
	})
	return code, out.String()
}

func TestOnlyAnAllowedRunnerMayReportAResult(t *testing.T) {
	t.Parallel()
	f := newRecordFixture(t)

	// The allowed runner reports its attempt: accepted, because the record is signed by
	// its own key and describes the job it was leased.
	old := f.push(f.record(1, f.runnerID, f.runKey), f.runKey+".pub")
	if code, out := f.preReceive("runner", f.runnerID, old, f.current); code != 0 {
		t.Fatalf("an allowed runner's record was refused:\n%s", out)
	}

	// A writer who is not on the runners list cannot report at all, even with a record
	// of its own making: whose build the host believes is the allowlist's question.
	other := f.record(2, f.otherID, f.otherKey)
	old = f.push(other, f.otherKey+".pub")
	code, out := f.preReceive("other", f.otherID, old, f.current)
	if code == 0 {
		t.Fatalf("a non-runner's record was accepted:\n%s", out)
	}
	if !strings.Contains(out, "not a runner") || !strings.Contains(out, "acl runners") {
		t.Fatalf("the refusal should say who may report and how to allow them:\n%s", out)
	}
}

func TestARecordMustBeSignedByTheAccountThatReportsIt(t *testing.T) {
	t.Parallel()
	f := newRecordFixture(t)

	// Signed by the other account's key while claiming to be the runner: the signature
	// is the attestation, so a record whose signer cannot prove it is refused.
	g := f.repo.Git()
	rec := f.record(1, f.runnerID, f.otherKey)
	commit, err := runs.WriteRecord(g, issues.Ref, rec, "runner", f.otherKey+".pub", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.UpdateRef(issues.Ref, commit); err != nil {
		t.Fatal(err)
	}
	code, out := f.preReceive("runner", f.runnerID, "", commit)
	if code == 0 {
		t.Fatalf("a record signed by another account was accepted:\n%s", out)
	}
	if !strings.Contains(out, "not signed by a key of") {
		t.Fatalf("the refusal should name the signature:\n%s", out)
	}

	// A record that names somebody else as its reporter, pushed by the runner, is the
	// same forgery from the other side.
	f2 := newRecordFixture(t)
	g2 := f2.repo.Git()
	rec2 := f2.record(1, f2.otherID, f2.runKey)
	commit2, err := runs.WriteRecord(g2, issues.Ref, rec2, "runner", f2.runKey+".pub", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := g2.UpdateRef(issues.Ref, commit2); err != nil {
		t.Fatal(err)
	}
	code, out = f2.preReceive("runner", f2.runnerID, "", commit2)
	if code == 0 {
		t.Fatalf("a record naming another account was accepted:\n%s", out)
	}
	if !strings.Contains(out, "pushed it") {
		t.Fatalf("the refusal should say who pushed it:\n%s", out)
	}
}

func TestAnUnsignedRecordIsRefused(t *testing.T) {
	t.Parallel()
	f := newRecordFixture(t)
	g := f.repo.Git()
	files, err := f.record(1, f.runnerID, f.runKey).Files()
	if err != nil {
		t.Fatal(err)
	}
	tree, err := gitx.WriteFlatTree(g, files)
	if err != nil {
		t.Fatal(err)
	}
	commit, err := g.CommitTreeAs(tree, "", "runs: a result nobody signed", "runner")
	if err != nil {
		t.Fatal(err)
	}
	if err := g.UpdateRef(issues.Ref, commit); err != nil {
		t.Fatal(err)
	}
	code, out := f.preReceive("runner", f.runnerID, "", commit)
	if code == 0 {
		t.Fatalf("an unsigned record was accepted:\n%s", out)
	}
	if !strings.Contains(out, "is not signed") {
		t.Fatalf("the refusal should say the commit is unsigned:\n%s", out)
	}
}

func TestARecordIsAppendOnlyAtTheGate(t *testing.T) {
	t.Parallel()
	f := newRecordFixture(t)
	g := f.repo.Git()
	f.push(f.record(1, f.runnerID, f.runKey), f.runKey+".pub")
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
	tree, err := gitx.WriteFlatTree(g, files)
	if err != nil {
		t.Fatal(err)
	}
	edited, err := g.CommitTreeAs(tree, f.current, "runs: an edit", "runner")
	if err != nil {
		t.Fatal(err)
	}
	code, out := f.preReceive("runner", f.runnerID, oldTip, edited)
	if code == 0 {
		t.Fatalf("an edited record was accepted:\n%s", out)
	}
	if !strings.Contains(out, "never rewritten or deleted") {
		t.Fatalf("the refusal should say records are append-only:\n%s", out)
	}
}

func TestARecordMustDescribeTheLeasedJob(t *testing.T) {
	t.Parallel()
	f := newRecordFixture(t)

	// An attempt number the queue is not on: a runner cannot invent attempt 99 for a
	// finished run and have the next rebuild believe it.
	g := f.repo.Git()
	rec := f.record(99, f.runnerID, f.runKey)
	commit, err := runs.WriteRecord(g, issues.Ref, rec, "runner", f.runKey+".pub", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.UpdateRef(issues.Ref, commit); err != nil {
		t.Fatal(err)
	}
	code, out := f.preReceive("runner", f.runnerID, "", commit)
	if code == 0 {
		t.Fatalf("a record for another attempt was accepted:\n%s", out)
	}
	if !strings.Contains(out, "attempt") {
		t.Fatalf("the refusal should name the attempt:\n%s", out)
	}
}

// A record added in a signed commit and then edited by an unsigned one inside the same
// push must be refused. The bytes at the tip are what a reader trusts, so the commit
// that *last touched* them is the one whose signature has to verify — an edit hidden
// behind a signed add is exactly the forgery a signature is supposed to stop.
func TestARecordEditedAfterASignedAddIsRefused(t *testing.T) {
	t.Parallel()
	f := newRecordFixture(t)
	g := f.repo.Git()
	rec := f.record(1, f.runnerID, f.runKey)
	files, err := rec.Files()
	if err != nil {
		t.Fatal(err)
	}
	tree, err := gitx.WriteFlatTree(g, files)
	if err != nil {
		t.Fatal(err)
	}
	signedAdd, err := g.CommitTreeAsSigned(tree, "", "runs: run "+rec.RunID+" attempt 1: success",
		"runner", f.runKey+".pub")
	if err != nil {
		t.Fatal(err)
	}
	// The same record, rewritten by an unsigned commit that says the job failed.
	edited := map[string][]byte{}
	for path, content := range files {
		edited[path] = content
	}
	recordPath := runs.RecordPath(rec.RunID, 1) + "/record.md"
	edited[recordPath] = []byte(strings.Replace(string(edited[recordPath]), "exit: 0", "exit: 1", 1))
	editedTree, err := gitx.WriteFlatTree(g, edited)
	if err != nil {
		t.Fatal(err)
	}
	unsignedEdit, err := g.CommitTreeAs(editedTree, signedAdd, "runs: an edit", "runner")
	if err != nil {
		t.Fatal(err)
	}
	if err := g.UpdateRef(issues.Ref, unsignedEdit); err != nil {
		t.Fatal(err)
	}
	code, out := f.preReceive("runner", f.runnerID, "", unsignedEdit)
	if code == 0 {
		t.Fatalf("an unsigned edit behind a signed add was accepted:\n%s", out)
	}
	if !strings.Contains(out, "is not signed") {
		t.Fatalf("the refusal should say the commit that carries the record is unsigned:\n%s", out)
	}
}
