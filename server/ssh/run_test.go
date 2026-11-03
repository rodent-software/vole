package ssh

// The run actions the browser offers are also CLI verbs, and both go through the
// same rules. These tests speak the runner protocol and the run-management verbs
// over real SSH channels: a stop request reaches a running runner on its next
// heartbeat, the stopped attempt keeps the canceled status, and a finished run can
// be queued again.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rodent-software/vole/ci/runs"
)

func TestAHeartbeatCarriesTheStopRequest(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	c := h.runner(t, h.keyPath)
	run, job := h.leaseRun(t, c, "build")

	// Nobody has asked yet, so the heartbeat is only a lease renewal.
	if rep := c.call(runnerRequest{Op: "heartbeat", Run: job.ID}); !rep.OK || rep.Cancel != "" {
		t.Fatalf("heartbeat before the request = %+v", rep)
	}

	ok, err := h.runs.CancelRunning(run.ID, h.repoName, "maintainer", time.Now().UTC())
	if err != nil || !ok {
		t.Fatalf("cancel running = %t, %v", ok, err)
	}
	// The lease is untouched: the runner still holds the job, and that is what makes
	// its partial attempt acceptable when it arrives.
	rep := c.call(runnerRequest{Op: "heartbeat", Run: job.ID})
	if !rep.OK || rep.Cancel != "maintainer" {
		t.Fatalf("heartbeat after the request = %+v", rep)
	}

	rec := recordFor(job, h.writerID)
	rec.Exit = 1
	for i := range rec.Steps {
		rec.Steps[i].Exit = 1
	}
	rep = c.call(runnerRequest{Op: "finish", Run: job.ID, Record: &rec})
	if !rep.OK {
		t.Fatalf("the stopped attempt was refused: %+v", rep)
	}
	got, err := h.runs.Get(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != runs.StatusCanceled || !got.CancelRequested || got.CancelActor != "maintainer" {
		t.Fatalf("run after the stopped attempt = %+v", got)
	}
}

// The CLI cancel asks the instance, not a clone: the queue and the access rules are
// both server-side. It is the same action the browser offers, over the key the
// account pushes with, and it writes the same audit record.
func TestTheCLICancelsARunningRun(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	runner := h.runner(t, h.keyPath)
	run, job := h.leaseRun(t, runner, "build")

	client := h.dial(t, h.keyPath)
	sess, err := client.NewSession()
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	defer sess.Close()
	out, err := sess.CombinedOutput("vole-run-cancel /demo.git " + run.ID)
	if err != nil {
		t.Fatalf("cancel: %v: %s", err, out)
	}
	if !strings.Contains(string(out), "stop") {
		t.Fatalf("cancel said %q, want the runner's next-heartbeat outcome", out)
	}

	got, err := h.runs.Get(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != runs.StatusRunning || !got.CancelRequested || got.CancelActor != h.writerID {
		t.Fatalf("run after the CLI cancel = %+v", got)
	}

	// The runner learns from the reply it already asks for.
	if rep := runner.call(runnerRequest{Op: "heartbeat", Run: job.ID}); !rep.OK || rep.Cancel != h.writerID {
		t.Fatalf("heartbeat after the CLI cancel = %+v", rep)
	}

	raw, err := os.ReadFile(filepath.Join(h.dir, "audit.log"))
	if err != nil {
		t.Fatalf("reading the audit log: %v", err)
	}
	audit := string(raw)
	for _, want := range []string{"run.cancel", h.writerID, h.repoName, run.ID} {
		if !strings.Contains(audit, want) {
			t.Fatalf("audit log does not name %q:\n%s", want, audit)
		}
	}
}

// Canceling is a maintainer capability, and the CLI asks the same rule the page
// does: a reader may look at a run and may not stop it.
func TestTheCLIWillNotCancelAsAReader(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	runner := h.runner(t, h.keyPath)
	run, _ := h.leaseRun(t, runner, "build")

	client := h.dial(t, h.roKey)
	sess, err := client.NewSession()
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	defer sess.Close()
	out, err := sess.CombinedOutput("vole-run-cancel /demo.git " + run.ID)
	if err == nil {
		t.Fatalf("a reader canceled a run: %s", out)
	}
	if !strings.Contains(string(out), "may not manage runs") {
		t.Fatalf("refusal = %q, want the missing capability", out)
	}
	got, err := h.runs.Get(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.CancelRequested {
		t.Fatalf("a reader's cancel was applied: %+v", got)
	}
}

// Rerun is the other action on a run page, and the CLI offers it with the same
// rule: a finished run is queued again with the job it already pinned, and the
// history of the attempt is kept.
func TestTheCLIRerunsAFinishedRun(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	runner := h.runner(t, h.keyPath)
	run, _ := h.leaseRun(t, runner, "build")
	if ok, err := h.runs.Finish(run.ID, h.writerID, 1, time.Now().UTC()); err != nil || !ok {
		t.Fatalf("finish = %t, %v", ok, err)
	}

	client := h.dial(t, h.keyPath)
	sess, err := client.NewSession()
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	defer sess.Close()
	out, err := sess.CombinedOutput("vole-run-rerun /demo.git " + run.ID)
	if err != nil {
		t.Fatalf("rerun: %v: %s", err, out)
	}
	if !strings.Contains(string(out), "queued") {
		t.Fatalf("rerun said %q, want a queued outcome", out)
	}

	got, err := h.runs.Get(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != runs.StatusQueued || got.Attempts != run.Attempts {
		t.Fatalf("run after the CLI rerun = %+v, want queued at the same attempt", got)
	}

	raw, err := os.ReadFile(filepath.Join(h.dir, "audit.log"))
	if err != nil {
		t.Fatalf("reading the audit log: %v", err)
	}
	audit := string(raw)
	for _, want := range []string{"run.rerun", h.writerID, h.repoName, run.ID} {
		if !strings.Contains(audit, want) {
			t.Fatalf("audit log does not name %q:\n%s", want, audit)
		}
	}
}

// A run that has not finished cannot be rerun: that would run the same job twice,
// not queue it again.
func TestTheCLIWillNotRerunARunningRun(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	runner := h.runner(t, h.keyPath)
	run, _ := h.leaseRun(t, runner, "build")

	client := h.dial(t, h.keyPath)
	sess, err := client.NewSession()
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	defer sess.Close()
	out, err := sess.CombinedOutput("vole-run-rerun /demo.git " + run.ID)
	if err == nil {
		t.Fatalf("a running run was rerun: %s", out)
	}
	if !strings.Contains(string(out), "only a finished run can be rerun") {
		t.Fatalf("refusal = %q, want the finished-run rule", out)
	}
	got, err := h.runs.Get(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != runs.StatusRunning {
		t.Fatalf("a refused rerun changed the run: %+v", got)
	}
}
