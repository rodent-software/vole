package ssh

// A finished run is stored by the server when the runner sends the record with its
// finish over the authenticated channel. These tests speak the runner protocol over a
// real SSH channel and check the boundary: the account comes from the key, the record
// must describe the job the queue handed out, and a retry of the same record is
// idempotent because the attempt is append-only.

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/rodent-software/vole/ci/runs"
	"github.com/rodent-software/vole/core/id"
	xssh "golang.org/x/crypto/ssh"
)

// runnerConn is the wire, as a runner would see it.
type runnerConn struct {
	t    *testing.T
	sess *xssh.Session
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

// recordFor builds the record a runner would send for a leased job.
func recordFor(job *runnerJob, signer string) runs.Record {
	now := time.Now().UTC()
	rec := runs.Record{
		RunID: job.ID, Attempt: job.Attempt, Repo: job.Repo, Ref: job.Ref,
		SHA: job.SHA, Workflow: job.Workflow, WorkflowSHA: job.WorkflowSHA,
		Job: job.Job, StepsSHA: job.StepsSHA, Exit: 0, Finished: now,
		Signer: signer,
	}
	if len(job.Steps) > 0 {
		rec.Steps = []runs.StepResult{{
			Name: job.Steps[0].Name, Started: now.Add(-time.Second), Finished: now, Exit: 0,
		}}
	}
	return rec
}

func TestAFinishStoresTheRecord(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	c := h.runner(t, h.keyPath)

	// Who am I: the reply names the account the connection authenticated as, so a runner
	// can say whose results it will report.
	who := c.call(runnerRequest{Op: "ping"})
	if !who.OK || who.Name != h.writerID {
		t.Fatalf("ping = %+v", who)
	}

	// The lease has to carry everything the record names: a runner cannot report what
	// it was never told.
	run, job := h.leaseRun(t, c, "build")
	if job.Ref != run.Ref || job.StepsSHA == "" || job.WorkflowSHA != run.WorkflowSHA ||
		job.Attempt != run.Attempts {
		t.Fatalf("lease = %+v, run = %+v", job, run)
	}

	// 1. Nothing sent: refused, and nothing recorded.
	rep := c.call(runnerRequest{Op: "finish", Run: job.ID})
	if rep.Error == "" || !strings.Contains(rep.Error, "did not send a record") {
		t.Fatalf("a finish with no record was accepted: %+v", rep)
	}
	if got, _ := h.runs.Get(run.ID); got.Status != runs.StatusRunning {
		t.Fatalf("a refused finish changed the run: %+v", got)
	}

	// 2. A record that names another account is refused: the channel decides who is
	// finishing, and the record has to be that account's.
	rec := recordFor(job, "01M5READER0000000000000000Z")
	rep = c.call(runnerRequest{Op: "finish", Run: job.ID, Record: &rec})
	if rep.Error == "" || !strings.Contains(rep.Error, "reporter") {
		t.Fatalf("a record naming another account was accepted: %+v", rep)
	}

	// 3. A record for an attempt the queue is not on is refused. Replay is how a
	// runner would try to rewrite the history of an attempt it never ran.
	rec = recordFor(job, h.writerID)
	rec.Attempt = job.Attempt + 6
	rep = c.call(runnerRequest{Op: "finish", Run: job.ID, Record: &rec})
	if rep.Error == "" || !strings.Contains(rep.Error, "attempt") {
		t.Fatalf("a record for another attempt was accepted: %+v", rep)
	}

	// 4. A record that describes another commit is refused.
	rec = recordFor(job, h.writerID)
	rec.SHA = strings.Repeat("ef", 20)
	rep = c.call(runnerRequest{Op: "finish", Run: job.ID, Record: &rec})
	if rep.Error == "" || !strings.Contains(rep.Error, "commit") {
		t.Fatalf("a record for another commit was accepted: %+v", rep)
	}

	// 5. The real thing: the server stores the attempt and the run's result.
	rec = recordFor(job, h.writerID)
	rep = c.call(runnerRequest{Op: "finish", Run: job.ID, Record: &rec})
	if rep.Error != "" || !rep.OK {
		t.Fatalf("a finish with a record was refused: %+v", rep)
	}
	got, err := h.runs.Get(run.ID)
	if err != nil || got == nil {
		t.Fatal(err)
	}
	if got.Status != runs.StatusSuccess || got.ExitCode != 0 {
		t.Fatalf("run = %+v", got)
	}
	att, err := h.runs.Attestation(run.ID)
	if err != nil || att == nil {
		t.Fatalf("no attestation: %v", err)
	}
	if att.Signer != h.writerID || att.CommitID != "" {
		t.Fatalf("attestation = %+v", att)
	}
	stored, err := h.runs.Attempt(run.ID, job.Attempt)
	if err != nil || stored == nil {
		t.Fatalf("the attempt was not stored: %v", err)
	}
	if stored.Signer != h.writerID || stored.SHA != job.SHA || len(stored.Steps) != 1 {
		t.Fatalf("stored attempt = %+v", stored)
	}

	// 6. A retry after a lost reply is the same attempt and is accepted.
	rep = c.call(runnerRequest{Op: "finish", Run: job.ID, Record: &rec})
	if rep.Error != "" || !rep.OK {
		t.Fatalf("a retry of the same record was refused: %+v", rep)
	}

	// 7. Different bytes for an attempt that already has a record are refused.
	changed := rec
	changed.Exit = 1
	rep = c.call(runnerRequest{Op: "finish", Run: job.ID, Record: &changed})
	if rep.OK {
		t.Fatalf("a rewritten record was accepted: %+v", rep)
	}
}
