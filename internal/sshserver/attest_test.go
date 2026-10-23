package sshserver

// A finished run is recorded because the runner published a signed commit, and the
// server creates nothing. These tests speak the runner protocol over a real SSH
// channel and put a record on the branch the way a runner does, because the property
// is about the boundary between two parties: the account comes from the key that
// opened the connection, the record comes from the push, and the finish only closes
// the lease and mirrors what the branch already says.

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rodent-software/vole/internal/id"
	"github.com/rodent-software/vole/internal/issues"
	"github.com/rodent-software/vole/internal/runs"
	"golang.org/x/crypto/ssh"
)

// runnerConn is the wire, as a runner would see it.
type runnerConn struct {
	t    *testing.T
	sess *ssh.Session
	enc  *json.Encoder
	dec  *json.Decoder
}

func (h *harness) runner(t *testing.T, keyPath string) *runnerConn {
	t.Helper()
	client := h.dial(t, keyPath)
	sess, err := client.NewSession()
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	t.Cleanup(func() { sess.Close() })
	stdin, err := sess.StdinPipe()
	if err != nil {
		t.Fatalf("stdin: %v", err)
	}
	stdout, err := sess.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout: %v", err)
	}
	if err := sess.Start("vole-runner"); err != nil {
		t.Fatalf("start vole-runner: %v", err)
	}
	return &runnerConn{t: t, sess: sess, enc: json.NewEncoder(stdin), dec: json.NewDecoder(stdout)}
}

func (c *runnerConn) call(req runnerRequest) runnerReply {
	c.t.Helper()
	if err := c.enc.Encode(req); err != nil {
		c.t.Fatalf("%s: %v", req.Op, err)
	}
	var rep runnerReply
	if err := c.dec.Decode(&rep); err != nil {
		c.t.Fatalf("%s: reading the reply: %v", req.Op, err)
	}
	return rep
}

// fingerprintOf is the key id a record names, read from the .pub the harness wrote.
func fingerprintOf(t *testing.T, keyPath string) string {
	t.Helper()
	line, err := os.ReadFile(keyPath + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	pub, _, _, _, err := ssh.ParseAuthorizedKey(line)
	if err != nil {
		t.Fatal(err)
	}
	return ssh.FingerprintSHA256(pub)
}

// leaseRun enqueues one job and leases it, returning the queue's view of the run and
// the job the runner was handed.
func (h *harness) leaseRun(t *testing.T, c *runnerConn, jobName string) (*runs.Run, *runnerJob) {
	t.Helper()
	runID, err := id.New(time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	run := runs.Run{
		ID:          runID,
		Repo:        h.repoName,
		Ref:         "refs/heads/main",
		Branch:      "main",
		SHA:         strings.Repeat("ab", 20),
		Workflow:    ".vole/workflows/ci.yaml",
		WorkflowSHA: strings.Repeat("cd", 20),
		Job:         jobName,
		Steps:       []runs.Step{{Name: "test", Run: "true"}},
		Created:     time.Now().UTC(),
	}
	// The unique index on (repo, ref, sha, workflow, job) is what makes ingestion
	// idempotent, so each case below is its own job.
	if _, err := h.runs.Enqueue(run, nil); err != nil {
		t.Fatal(err)
	}
	lease := c.call(runnerRequest{Op: "lease"})
	if lease.Run == nil {
		t.Fatalf("no job was leased for %s: %+v", jobName, lease)
	}
	got, err := h.runs.Get(lease.Run.ID)
	if err != nil || got == nil {
		t.Fatalf("the leased run is not in the queue: %v", err)
	}
	return got, lease.Run
}

// publishRecord puts a record on the branch the way a runner does: one signed commit,
// written straight into the server's repository so the test does not have to drive a
// second push protocol.
func (h *harness) publishRecord(t *testing.T, job *runnerJob, attempt int, signer, keyPath string) string {
	t.Helper()
	m, err := h.repos.Open(h.repoName)
	if err != nil {
		t.Fatal(err)
	}
	rec := runs.Record{
		RunID: job.ID, Attempt: attempt, Repo: h.repoName, Ref: job.Ref,
		SHA: job.SHA, Workflow: job.Workflow, WorkflowSHA: job.WorkflowSHA,
		Job: job.Job, StepsSHA: job.StepsSHA, Exit: 0, Finished: time.Now().UTC(),
		Signer: signer, Key: fingerprintOf(t, keyPath),
	}
	commit, err := runs.WriteRecord(m.Git(), issues.Ref, rec, "writer", keyPath+".pub", nil)
	if err != nil {
		t.Fatalf("publishing the record: %v", err)
	}
	return commit
}

// A finish cannot invent a result: without a record on the branch it is refused, and
// with one it mirrors what the runner already published.
func TestAFinishMirrorsTheRecordAndCreatesNothing(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	c := h.runner(t, h.keyPath)

	// Who am I: the reply names the account and its keys, so a runner can check the
	// key it intends to sign with before it starts work.
	who := c.call(runnerRequest{Op: "ping"})
	if !who.OK || who.Account != h.writerID || len(who.Keys) == 0 {
		t.Fatalf("ping = %+v", who)
	}

	// The lease has to carry everything the record names: a runner cannot report what
	// it was never told.
	run, job := h.leaseRun(t, c, "build")
	if job.Ref != run.Ref || job.StepsSHA == "" || job.WorkflowSHA != run.WorkflowSHA ||
		job.Attempt != run.Attempts {
		t.Fatalf("lease = %+v, run = %+v", job, run)
	}

	// 1. Nothing on the branch: refused, and nothing recorded.
	rep := c.call(runnerRequest{Op: "finish", Run: job.ID})
	if rep.Error == "" || !strings.Contains(rep.Error, "no record") {
		t.Fatalf("a finish with no record was accepted: %+v", rep)
	}
	if got, _ := h.runs.Get(run.ID); got.Status != runs.StatusRunning {
		t.Fatalf("a refused finish changed the run: %+v", got)
	}

	// 2. A record that names another account is refused: the channel decides who is
	// finishing, and the record has to be that account's.
	_, job2 := h.leaseRun(t, c, "check")
	h.publishRecord(t, job2, 1, "01M5READER0000000000000000Z", h.keyPath)
	rep = c.call(runnerRequest{Op: "finish", Run: job2.ID})
	if rep.Error == "" || !strings.Contains(rep.Error, "another account") {
		t.Fatalf("a record naming another account was accepted: %+v", rep)
	}

	// 3. A record for an attempt the queue is not on is refused. Replay is how a
	// runner would try to rewrite the history of an attempt it never ran.
	_, job3 := h.leaseRun(t, c, "audit")
	h.publishRecord(t, job3, 7, h.writerID, h.keyPath)
	rep = c.call(runnerRequest{Op: "finish", Run: job3.ID})
	if rep.Error == "" || !strings.Contains(rep.Error, "attempt 7") {
		t.Fatalf("a record for another attempt was accepted: %+v", rep)
	}

	// 4. The real thing: the runner published attempt 1, signed, and the finish mirrors
	// it into the queue.
	run4, job4 := h.leaseRun(t, c, "release")
	commit := h.publishRecord(t, job4, run4.Attempts, h.writerID, h.keyPath)
	rep = c.call(runnerRequest{Op: "finish", Run: job4.ID})
	if rep.Error != "" || !rep.OK {
		t.Fatalf("a finish with a signed record was refused: %+v", rep)
	}
	got, err := h.runs.Get(run4.ID)
	if err != nil || got == nil {
		t.Fatal(err)
	}
	if got.Status != runs.StatusSuccess || got.ExitCode != 0 {
		t.Fatalf("run = %+v", got)
	}
	att, err := h.runs.Attestation(run4.ID)
	if err != nil || att == nil {
		t.Fatalf("no attestation: %v", err)
	}
	if att.Signer != h.writerID || att.Fingerprint != fingerprintOf(t, h.keyPath) {
		t.Fatalf("attestation = %+v", att)
	}
	// The mirrored row points back at the commit, which is where the proof lives.
	if att.CommitID != commit {
		t.Fatalf("attestation names commit %q, want %q", att.CommitID, commit)
	}
}
