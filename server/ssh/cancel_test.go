package ssh

// A stop request reaches a running runner on its next heartbeat and nowhere else.
// These tests speak the runner protocol over a real SSH channel, because the reply
// is the contract: a runner stops when the server says so, and the attempt it sends
// back keeps the canceled status.

import (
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
