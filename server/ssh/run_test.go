package ssh

// The run actions the browser offers are also CLI verbs, and both go through the
// same rules. These tests speak the runner protocol and the run-management verbs
// over real SSH channels: a stop request reaches a running runner on its next
// heartbeat, the stopped attempt keeps the canceled status, and a finished run can
// be queued again.

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/core/id"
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

// A running runner reports step boundaries on the same channel as its log. The
// event is checked against the pinned workflow and the lease, so a page can render
// a live step without trusting a name the job never asked for.
func TestStepEventsAreScopedToTheRunAndLease(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	c := h.runner(t, h.keyPath)
	run, job := h.leaseRun(t, c, "build")

	started := time.Now().UTC()
	ev := runs.StepEvent{
		Attempt: job.Attempt, Number: 1, Name: job.Steps[0].Name,
		Status: runs.StatusRunning, Started: started,
	}
	if rep := c.call(runnerRequest{Op: "step", Run: job.ID, Step: &ev}); !rep.OK {
		t.Fatalf("step start was refused: %+v", rep)
	}
	live, err := h.runs.LiveSteps(run.ID, run.Attempts)
	if err != nil || len(live) != 1 || live[0].Status != runs.StatusRunning ||
		live[0].Name != job.Steps[0].Name {
		t.Fatalf("live steps = %+v, %v", live, err)
	}

	// A name the workflow never pinned is not a step this run may report.
	bad := ev
	bad.Name = "not-the-step"
	if rep := c.call(runnerRequest{Op: "step", Run: job.ID, Step: &bad}); rep.Error == "" {
		t.Fatal("a step event with a made-up name was accepted")
	}
	// Nor is a status outside the live vocabulary.
	bad = ev
	bad.Status = "finished"
	if rep := c.call(runnerRequest{Op: "step", Run: job.ID, Step: &bad}); rep.Error == "" {
		t.Fatal("a step event with an unknown status was accepted")
	}

	ev.Status = runs.StatusSuccess
	ev.Finished = started.Add(2 * time.Second)
	ev.LogSize = 12
	if rep := c.call(runnerRequest{Op: "step", Run: job.ID, Step: &ev}); !rep.OK {
		t.Fatalf("step finish was refused: %+v", rep)
	}
	live, err = h.runs.LiveSteps(run.ID, run.Attempts)
	if err != nil || len(live) != 1 || live[0].Status != runs.StatusSuccess ||
		live[0].LogSize != 12 {
		t.Fatalf("finished live step = %+v, %v", live, err)
	}
}

// The setup step is the runner's own work, so it is number 0 and carries the
// runner's name for it. The page can tail it before the first workflow step starts;
// a step event that claims a workflow number this run never pinned is still refused.
func TestTheSetupStepIsLiveBeforeTheFirstStep(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	c := h.runner(t, h.keyPath)
	run, job := h.leaseRun(t, c, "build")

	started := time.Now().UTC()
	ev := runs.StepEvent{
		Attempt: job.Attempt, Number: 0, Name: runs.SetupStepName,
		Status: runs.StatusRunning, Started: started,
	}
	if rep := c.call(runnerRequest{Op: "step", Run: job.ID, Step: &ev}); !rep.OK {
		t.Fatalf("setup start was refused: %+v", rep)
	}
	live, err := h.runs.LiveSteps(run.ID, run.Attempts)
	if err != nil || len(live) != 1 || live[0].Number != 0 || live[0].Name != runs.SetupStepName {
		t.Fatalf("live steps = %+v, %v", live, err)
	}

	// Number 0 is the setup step, not a place to put a workflow step the run never
	// declared.
	bad := ev
	bad.Name = job.Steps[0].Name
	if rep := c.call(runnerRequest{Op: "step", Run: job.ID, Step: &bad}); rep.Error == "" {
		t.Fatal("a setup event named after a workflow step was accepted")
	}

	ev.Status, ev.Finished, ev.LogSize = runs.StatusSuccess, started.Add(3*time.Second), 12
	if rep := c.call(runnerRequest{Op: "step", Run: job.ID, Step: &ev}); !rep.OK {
		t.Fatalf("setup finish was refused: %+v", rep)
	}
	live, err = h.runs.LiveSteps(run.ID, run.Attempts)
	if err != nil || len(live) != 1 || live[0].Status != runs.StatusSuccess ||
		live[0].Duration() != 3*time.Second || live[0].LogSize != 12 {
		t.Fatalf("finished live setup = %+v, %v", live, err)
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

// A reader may diagnose a failure: list the repository's runs, open one and read the
// bytes its runner wrote. The log verb is the one command whose stdout is data, so a
// refusal must arrive on stderr; otherwise a redirect would put an error at the top
// of a file somebody is about to read.
func TestTheCLIReadsARunAndItsLog(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	runner := h.runner(t, h.keyPath)
	run, job := h.leaseRun(t, runner, "build")

	logText := "building image\nstep failed: want 1, got 2\n"
	if _, err := h.logs.Append(h.repoName, run.ID, 1, 0, []byte(logText)); err != nil {
		t.Fatalf("append log: %v", err)
	}
	rec := recordFor(job, h.writerID)
	rec.Exit = 1
	rec.LogSize = int64(len(logText))
	rec.Steps[0].Exit = 1
	rec.Steps[0].LogOffset = 0
	rec.Steps[0].LogSize = int64(len(logText))
	if rep := runner.call(runnerRequest{Op: "finish", Run: job.ID, Record: &rec}); !rep.OK {
		t.Fatalf("finish: %+v", rep)
	}

	// The reader's key, not the writer's: looking is the read capability.
	out, err := runCLI(t, h, h.roKey, "vole-run-list /demo.git - - - 10")
	if err != nil {
		t.Fatalf("list: %v: %s", err, out)
	}
	for _, want := range []string{run.ID, "failed", ".vole/workflows/ci.yaml", "build", "yes"} {
		if !strings.Contains(string(out), want) {
			t.Fatalf("list does not name %q:\n%s", want, out)
		}
	}

	out, err = runCLI(t, h, h.roKey, "vole-run-show /demo.git "+run.ID)
	if err != nil {
		t.Fatalf("show: %v: %s", err, out)
	}
	for _, want := range []string{
		"id:         " + run.ID,
		"status:     failed (exit 1)",
		"steps:",
		"1. test",
		"failed",
		"logs:",
		"attempt 1",
		"artifacts:",
	} {
		if !strings.Contains(string(out), want) {
			t.Fatalf("show does not contain %q:\n%s", want, out)
		}
	}

	out, err = runCLI(t, h, h.roKey, "vole-run-log /demo.git "+run.ID+" 0 0")
	if err != nil {
		t.Fatalf("log: %v: %s", err, out)
	}
	if string(out) != logText {
		t.Fatalf("log = %q, want %q", out, logText)
	}

	out, err = runCLI(t, h, h.roKey, "vole-run-log /demo.git "+run.ID+" 1 1")
	if err != nil {
		t.Fatalf("step log: %v: %s", err, out)
	}
	if string(out) != logText {
		t.Fatalf("step log = %q, want %q", out, logText)
	}

	// A run id from another repository is not a cross-repository read, even though
	// the id is valid and the account can read this repository.
	other, err := id.New(time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	otherRun := run
	otherRun.ID = other
	otherRun.Repo = "other"
	if _, err := h.runs.Enqueue(*otherRun, nil); err != nil {
		t.Fatal(err)
	}
	out, err = runCLI(t, h, h.roKey, "vole-run-show /demo.git "+other)
	if err == nil {
		t.Fatalf("a run from another repository was shown: %s", out)
	}
	if !strings.Contains(string(out), "no run") {
		t.Fatalf("refusal = %q, want a miss in this repository", out)
	}
}

// A log refusal belongs on stderr, so a redirect gets the log or nothing. The empty
// stdout is the contract; the exit status is how a script learns to read stderr.
func TestTheCLIRefusesAMissingLogWithoutWritingStdout(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	runner := h.runner(t, h.keyPath)
	run, job := h.leaseRun(t, runner, "build")
	if ok, err := h.runs.Finish(run.ID, h.writerID, 0, time.Now().UTC()); err != nil || !ok {
		t.Fatalf("finish = %t, %v", ok, err)
	}
	_ = job

	client := h.dial(t, h.roKey)
	sess, err := client.NewSession()
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	defer sess.Close()
	stdout, err := sess.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout: %v", err)
	}
	stderr, err := sess.StderrPipe()
	if err != nil {
		t.Fatalf("stderr: %v", err)
	}
	if err := sess.Start("vole-run-log /demo.git " + run.ID + " 0 0"); err != nil {
		t.Fatalf("start: %v", err)
	}
	data, _ := io.ReadAll(stdout)
	reason, _ := io.ReadAll(stderr)
	if err := sess.Wait(); err == nil {
		t.Fatalf("a missing log succeeded")
	}
	if len(data) != 0 {
		t.Fatalf("stdout = %q, want no log bytes", data)
	}
	if !strings.Contains(string(reason), "no log") {
		t.Fatalf("stderr = %q, want the missing-log reason", reason)
	}
}

// runCLI runs one verb on a fresh session: an ssh session carries one command, and a
// second CombinedOutput on the same session is a test bug, not a server refusal.
func runCLI(t *testing.T, h *harness, keyPath, command string) (string, error) {
	t.Helper()
	client := h.dial(t, keyPath)
	sess, err := client.NewSession()
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	defer sess.Close()
	out, err := sess.CombinedOutput(command)
	return string(out), err
}

// The change page's Runs tab names the head's runs. The CLI's `change show` uses the
// same map so a reviewer can carry an id straight to `run show`; the id is the part
// that was previously only in the browser.
func TestChangeStatusNamesTheHeadRun(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	runner := h.runner(t, h.keyPath)
	run, _ := h.leaseRun(t, runner, "build")
	var out strings.Builder
	writeRunLines(&out, h.runs, h.repoName, run.SHA, "head")
	for _, want := range []string{"run: " + run.ID, "running", ".vole/workflows/ci.yaml/build", "(head)"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("status line does not contain %q:\n%s", want, out.String())
		}
	}
}
